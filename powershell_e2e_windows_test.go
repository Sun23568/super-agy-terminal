//go:build windows

package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"superter/internal/history"
	"superter/internal/pane"
	"superter/internal/psguard"
	"superter/internal/pty"
	"superter/internal/state"
	"superter/internal/terminal"
)

type captureEvents struct {
	mu     sync.Mutex
	out    map[string]*bytes.Buffer
	exits  chan string
	states []string
	alerts []string
}

func newCaptureEvents() *captureEvents {
	return &captureEvents{
		out:   map[string]*bytes.Buffer{},
		exits: make(chan string, 16),
	}
}

func (c *captureEvents) Data(id string, data []byte) {
	c.mu.Lock()
	buf := c.out[id]
	if buf == nil {
		buf = &bytes.Buffer{}
		c.out[id] = buf
	}
	buf.Write(data)
	c.mu.Unlock()
}

func (c *captureEvents) Output(id string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if buf := c.out[id]; buf != nil {
		return buf.String()
	}
	return ""
}

func (c *captureEvents) Exit(id string)                  { c.exits <- id }
func (c *captureEvents) Conv(string, string)             {}
func (c *captureEvents) Restarted(pane.Info, string)     {}
func (c *captureEvents) Renamed(string, string)          {}
func (c *captureEvents) PermissionPolicy(string, string) {}
func (c *captureEvents) AgyState(_ string, st pane.AgyState) {
	c.mu.Lock()
	c.states = append(c.states, string(st))
	c.mu.Unlock()
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out after %v waiting for: %s", timeout, desc)
}

func pidAlive(pid uint32) bool {
	procs, err := psguard.Snapshot()
	if err != nil {
		return false
	}
	for _, p := range procs {
		if p.PID == pid {
			return true
		}
	}
	return false
}

// TestPowerShellE2EPlainIOAndChildReclamation verifies real ConPTY + PowerShell on Windows:
// - working directory with spaces & Chinese characters
// - I/O (including UTF-8 Chinese text)
// - terminal resize reflected in PowerShell console size
// - Ctrl+C interrupting a running command
// - closing pane reclaims root PowerShell and spawned child processes
// - zero wsl.exe invocations or child processes
func TestPowerShellE2EPlainIOAndChildReclamation(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping live ConPTY test in -short mode")
	}

	tmp := t.TempDir()
	workDir := filepath.Join(tmp, "测试 目录 space")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	sysRoot := os.Getenv("SystemRoot")
	if sysRoot == "" {
		sysRoot = `C:\Windows`
	}
	psBackend := terminal.NewPowerShell(terminal.PowerShellConfig{
		PathEnv:         os.Getenv("PATH"),
		LocalAppData:    os.Getenv("LOCALAPPDATA"),
		UserProfile:     os.Getenv("USERPROFILE"),
		ProgramFiles:    os.Getenv("ProgramFiles"),
		ProgramFilesX86: os.Getenv("ProgramFiles(x86)"),
		SystemRoot:      sysRoot,
		KillTree:        killProcessTree,
	})
	if psBackend.ShellPath() == "" {
		t.Skip("PowerShell not installed")
	}

	wslCalled := false
	wslBackend := terminal.NewWSL(terminal.WSLConfig{
		CmdExe: filepath.Join(sysRoot, "System32", "cmd.exe"),
		KillInWSL: func(string) error {
			wslCalled = true
			return nil
		},
	})
	reg := terminal.NewRegistry(terminal.KindPowerShell, psBackend, wslBackend)

	hist, err := history.Open(filepath.Join(tmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	ev := newCaptureEvents()
	mgr := pane.New(pane.Deps{
		Start:     pty.Start,
		History:   hist,
		Events:    ev,
		Backends:  reg,
		BaseEnv:   os.Environ(),
		DataDir:   tmp,
		CtrlCWait: 500 * time.Millisecond,
	})
	t.Cleanup(func() { mgr.CloseAll() })

	info, err := mgr.CreateWithTerminal(workDir, pane.ModePlain, terminal.KindPowerShell, 90, 28)
	if err != nil {
		t.Fatalf("CreateWithTerminal(plain powershell) failed: %v", err)
	}
	tracked := mgr.TrackedPanes()
	if len(tracked) != 1 {
		t.Fatalf("expected 1 tracked pane, got %+v", tracked)
	}
	rootPID := tracked[0].PID

	// 1. Verify working directory (spaces + Chinese) and I/O.
	markerFile := filepath.Join(tmp, "pwd_check.txt")
	cmd := "[System.IO.File]::WriteAllText('" + markerFile + "', $PWD.Path); Write-Output 'E2E_IO_OK_中文'\r"
	if err := mgr.Write(info.ID, []byte(cmd)); err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	waitUntil(t, 10*time.Second, "PWD marker file and IO echo", func() bool {
		b, err := os.ReadFile(markerFile)
		if err != nil {
			return false
		}
		return strings.EqualFold(strings.TrimSpace(string(b)), workDir) &&
			strings.Contains(ev.Output(info.ID), "E2E_IO_OK_")
	})

	// 2. Verify terminal resize is applied to the live ConPTY session.
	if err := mgr.Resize(info.ID, 132, 42); err != nil {
		t.Fatalf("Resize failed: %v", err)
	}
	sizeFile := filepath.Join(tmp, "size_check.txt")
	sizeCmd := "[System.IO.File]::WriteAllText('" + sizeFile + "', \"$($Host.UI.RawUI.WindowSize.Width)x$($Host.UI.RawUI.WindowSize.Height)\")\r"
	if err := mgr.Write(info.ID, []byte(sizeCmd)); err != nil {
		t.Fatalf("Write size cmd failed: %v", err)
	}
	waitUntil(t, 10*time.Second, "ConPTY resize to 132x42", func() bool {
		b, err := os.ReadFile(sizeFile)
		return err == nil && strings.TrimSpace(string(b)) == "132x42"
	})

	// 3. Verify Ctrl+C interrupts a running command and returns control to the PowerShell prompt.
	// The child can disappear before PowerShell finishes handling the interrupt.
	// Use an unambiguous prompt marker so the next command cannot be discarded.
	if err := mgr.Write(info.ID, []byte("function global:prompt { 'CTRL_' + 'READY> ' }; ping.exe -n 60 127.0.0.1\r")); err != nil {
		t.Fatalf("Write ping failed: %v", err)
	}
	waitUntil(t, 10*time.Second, "ping.exe descendant started", func() bool {
		procs, err := psguard.Snapshot()
		return err == nil && psguard.HasDescendant(procs, []uint32{rootPID}, "ping.exe")[rootPID]
	})
	if err := mgr.Write(info.ID, []byte{3}); err != nil {
		t.Fatalf("Write Ctrl+C failed: %v", err)
	}
	afterCtrlCFile := filepath.Join(tmp, "after_ctrlc.txt")
	waitUntil(t, 10*time.Second, "ping.exe terminated by Ctrl+C and shell prompt returned", func() bool {
		procs, err := psguard.Snapshot()
		return err == nil && !psguard.HasDescendant(procs, []uint32{rootPID}, "ping.exe")[rootPID] &&
			strings.Contains(ev.Output(info.ID), "CTRL_READY>")
	})
	if err := mgr.Write(info.ID, []byte("[System.IO.File]::WriteAllText('"+afterCtrlCFile+"', 'ALIVE')\r")); err != nil {
		t.Fatalf("Write after Ctrl+C failed: %v", err)
	}
	waitUntil(t, 10*time.Second, "PowerShell still responsive after Ctrl+C", func() bool {
		b, err := os.ReadFile(afterCtrlCFile)
		return err == nil && strings.TrimSpace(string(b)) == "ALIVE"
	})

	// 4. Spawn a persistent child process, verify ZERO wsl.exe in tree, then close pane and verify full process-tree reclamation.
	childPIDFile := filepath.Join(tmp, "child_pid.txt")
	spawnCmd := "$p = Start-Process -FilePath 'ping.exe' -ArgumentList '-n','120','127.0.0.1' -NoNewWindow -PassThru; [System.IO.File]::WriteAllText('" + childPIDFile + "', [string]$p.Id)\r"
	if err := mgr.Write(info.ID, []byte(spawnCmd)); err != nil {
		t.Fatalf("Write spawn child failed: %v", err)
	}
	var childPID uint32
	waitUntil(t, 10*time.Second, "child ping.exe PID recorded", func() bool {
		b, err := os.ReadFile(childPIDFile)
		if err != nil {
			return false
		}
		n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 32)
		if err != nil || n == 0 {
			return false
		}
		childPID = uint32(n)
		return pidAlive(childPID)
	})

	if procs, err := psguard.Snapshot(); err == nil {
		if psguard.HasDescendant(procs, []uint32{rootPID}, "wsl.exe")[rootPID] {
			t.Fatal("PowerShell pane must not spawn wsl.exe")
		}
	}

	if err := mgr.Close(info.ID); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	select {
	case got := <-ev.exits:
		if got != info.ID {
			t.Fatalf("exit id = %q, want %q", got, info.ID)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timeout waiting for pane exit event")
	}

	waitUntil(t, 5*time.Second, "root PowerShell and child ping.exe reclaimed", func() bool {
		return !pidAlive(rootPID) && !pidAlive(childPID)
	})
	if wslCalled {
		t.Fatal("PowerShell mode must never call KillInWSL / wsl.exe")
	}
}

// TestPowerShellE2ENativeAgyLifecycle verifies real ConPTY + PowerShell + installed agy.exe:
// - locates agy.exe (PATH or %LOCALAPPDATA%\agy\bin\agy.exe)
// - starts agy.exe in a Windows working directory with spaces & Chinese characters
// - confirms ZERO PowerShell patrol alerts, ZERO wsl.exe calls, log file creation, resize, Ctrl+C exit -> state=exited
// - confirms pane close reclaims PowerShell + agy.exe completely
// - verifies missing agy.exe prompt when agy.exe is unavailable
func TestPowerShellE2ENativeAgyLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping live agy ConPTY test in -short mode")
	}

	sysRoot := os.Getenv("SystemRoot")
	if sysRoot == "" {
		sysRoot = `C:\Windows`
	}
	agyExe := terminal.LocateAgyExe(os.Getenv("PATH"), "", os.Getenv("LOCALAPPDATA"), fileExists)
	if agyExe == "" {
		t.Skip("native agy.exe not installed on this machine")
	}

	tmp := t.TempDir()
	workDir := filepath.Join(tmp, "原生 agy 中文目录")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	psBackend := terminal.NewPowerShell(terminal.PowerShellConfig{
		PathEnv:         os.Getenv("PATH"),
		LocalAppData:    os.Getenv("LOCALAPPDATA"),
		UserProfile:     os.Getenv("USERPROFILE"),
		ProgramFiles:    os.Getenv("ProgramFiles"),
		ProgramFilesX86: os.Getenv("ProgramFiles(x86)"),
		SystemRoot:      sysRoot,
		KillTree:        killProcessTree,
	})
	wslCalled := false
	wslBackend := terminal.NewWSL(terminal.WSLConfig{
		CmdExe: filepath.Join(sysRoot, "System32", "cmd.exe"),
		KillInWSL: func(string) error {
			wslCalled = true
			return nil
		},
	})
	reg := terminal.NewRegistry(terminal.KindPowerShell, psBackend, wslBackend)

	hist, err := history.Open(filepath.Join(tmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	app, _ := newReadyApp(t, state.State{}, hist)
	app.backends = reg
	app.psBackend = psBackend
	app.wslBackend = wslBackend

	var mu sync.Mutex
	var alerts []string
	var agyStates []string
	outBuf := map[string]*bytes.Buffer{}
	exits := make(chan string, 8)
	app.emitFn = func(event string, payload any) {
		mu.Lock()
		defer mu.Unlock()
		switch event {
		case "pane:alert":
			if m, ok := payload.(map[string]string); ok {
				alerts = append(alerts, m["message"])
			}
		case "pane:agy-state":
			if m, ok := payload.(map[string]string); ok {
				agyStates = append(agyStates, m["id"]+":"+m["state"])
			}
		case "pane:data":
			if m, ok := payload.(map[string]string); ok {
				b := outBuf[m["id"]]
				if b == nil {
					b = &bytes.Buffer{}
					outBuf[m["id"]] = b
				}
				chunk, _ := base64.StdEncoding.DecodeString(m["data"])
				b.Write(chunk)
			}
		case "pane:exit":
			if m, ok := payload.(map[string]string); ok {
				exits <- m["id"]
			}
		}
	}

	app.mgr = pane.New(pane.Deps{
		Start:      pty.Start,
		History:    hist,
		Events:     emitter{app},
		Backends:   reg,
		HasProcess: app.hasProcessForPID,
		BaseEnv:    os.Environ(),
		DataDir:    tmp,
		CtrlCWait:  1 * time.Second,
	})
	t.Cleanup(func() { app.mgr.CloseAll() })

	// 1. Launch native agy.exe inside PowerShell in the Chinese+space working directory.
	info, err := app.CreatePaneWithTerminal(workDir, string(pane.ModeAgy), "powershell", 100, 30)
	if err != nil {
		t.Fatalf("CreatePaneWithTerminal(powershell, agy) failed: %v", err)
	}
	tracked := app.mgr.TrackedPanes()
	if len(tracked) != 1 {
		t.Fatalf("expected 1 tracked pane, got %+v", tracked)
	}
	rootPID := tracked[0].PID
	logPath := psBackend.LogPathLocal(tmp, info.ID)
	statePath := psBackend.StatePathLocal(tmp, info.ID)

	reported := map[uint32]bool{}
	var agyPID uint32
	waitUntil(t, 20*time.Second, "agy.exe running in PowerShell ConPTY and log file written", func() bool {
		app.guardOnce(reported)
		procs, err := psguard.Snapshot()
		if err != nil {
			return false
		}
		if psguard.HasDescendant(procs, []uint32{rootPID}, "wsl.exe")[rootPID] {
			t.Errorf("unexpected wsl.exe descendant in PowerShell agy pane")
		}
		for _, pid := range psguard.Descendants(procs, rootPID) {
			for _, pr := range procs {
				if pr.PID == pid && strings.EqualFold(pr.Exe, "agy.exe") {
					agyPID = pid
				}
			}
		}
		logBytes, logErr := os.ReadFile(logPath)
		stBytes, stErr := os.ReadFile(statePath)
		return agyPID > 0 &&
			logErr == nil && strings.Contains(string(logBytes), "CLI ready for user input") &&
			stErr == nil && strings.TrimSpace(string(stBytes)) == "running"
	})

	mu.Lock()
	if len(alerts) != 0 {
		t.Fatalf("PowerShell agy pane triggered unexpected PowerShell patrol alerts: %v", alerts)
	}
	mu.Unlock()

	// 2. Resize running agy TUI pane.
	if err := app.ResizePane(info.ID, 120, 36); err != nil {
		t.Fatalf("ResizePane failed: %v", err)
	}

	// The log's ready marker precedes the interactive prompt in agy 1.6.
	output := func() string {
		mu.Lock()
		defer mu.Unlock()
		if buf := outBuf[info.ID]; buf != nil {
			return strings.ToLower(buf.String())
		}
		return ""
	}
	// Resize repaints the TUI in several passes. Wait for it to settle before sending input.
	lastSize := 0
	changed := time.Now()
	waitUntil(t, 10*time.Second, "agy interactive screen", func() bool {
		text := output()
		if len(text) != lastSize {
			lastSize = len(text)
			changed = time.Now()
		}
		if time.Since(changed) < 500*time.Millisecond {
			return false
		}
		return strings.Contains(text, "trust this folder") || strings.Contains(text, "shortcuts") ||
			strings.Contains(text, "type your") || strings.Contains(text, "ctrl+c")
	})

	// 3. Send Ctrl+C twice, waiting for the CLI to acknowledge the first one.
	if err := app.WritePane(info.ID, "\x03"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 5*time.Second, "agy acknowledged first Ctrl+C", func() bool {
		return strings.Contains(output(), "again to exit") || !pidAlive(agyPID)
	})
	if pidAlive(agyPID) {
		if err := app.WritePane(info.ID, "\x03"); err != nil {
			t.Fatal(err)
		}
	}

	waitUntil(t, 15*time.Second, "agy.exe exited after Ctrl+C and state transitioned to exited", func() bool {
		app.guardOnce(reported)
		if pidAlive(agyPID) {
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		for _, s := range agyStates {
			if s == info.ID+":exited" {
				return true
			}
		}
		return false
	})

	// 4. Close the pane and verify root PowerShell process is reclaimed.
	if err := app.ClosePane(info.ID); err != nil {
		t.Fatalf("ClosePane failed: %v", err)
	}
	select {
	case got := <-exits:
		if got != info.ID {
			t.Fatalf("exit id = %q want %q", got, info.ID)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timeout waiting for agy pane exit")
	}
	waitUntil(t, 5*time.Second, "root PowerShell reclaimed after close", func() bool {
		return !pidAlive(rootPID) && !pidAlive(agyPID)
	})

	// 5. Launch a second native agy.exe pane and close it while agy.exe is STILL running to verify forced child reclamation.
	info2, err := app.CreatePaneWithTerminal(workDir, string(pane.ModeAgy), "powershell", 100, 30)
	if err != nil {
		t.Fatalf("second CreatePaneWithTerminal(powershell, agy) failed: %v", err)
	}
	tracked2 := app.mgr.TrackedPanes()
	if len(tracked2) != 1 {
		t.Fatalf("expected 1 tracked pane, got %+v", tracked2)
	}
	rootPID2 := tracked2[0].PID
	var agyPID2 uint32
	waitUntil(t, 20*time.Second, "second agy.exe process started", func() bool {
		procs, err := psguard.Snapshot()
		if err != nil {
			return false
		}
		for _, pid := range psguard.Descendants(procs, rootPID2) {
			for _, pr := range procs {
				if pr.PID == pid && strings.EqualFold(pr.Exe, "agy.exe") {
					agyPID2 = pid
					return true
				}
			}
		}
		return false
	})

	if err := app.ClosePane(info2.ID); err != nil {
		t.Fatalf("ClosePane(info2) failed: %v", err)
	}
	select {
	case got := <-exits:
		if got != info2.ID {
			t.Fatalf("exit id = %q want %q", got, info2.ID)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timeout waiting for second agy pane exit")
	}
	waitUntil(t, 5*time.Second, "second PowerShell and running agy.exe reclaimed on close", func() bool {
		return !pidAlive(rootPID2) && !pidAlive(agyPID2)
	})

	// 6. Verify missing agy.exe prompt.
	missingBackend := terminal.NewPowerShell(terminal.PowerShellConfig{
		PathEnv:      filepath.Join(sysRoot, "System32", "WindowsPowerShell", "v1.0"),
		LocalAppData: filepath.Join(tmp, "empty-localappdata"),
		SystemRoot:   sysRoot,
		KillTree:     killProcessTree,
		LocateAgyFn:  func() string { return "" },
	})
	missingReg := terminal.NewRegistry(terminal.KindPowerShell, missingBackend)
	missingMgr := pane.New(pane.Deps{
		Start:    pty.Start,
		History:  hist,
		Backends: missingReg,
		BaseEnv:  os.Environ(),
		DataDir:  tmp,
	})
	t.Cleanup(func() { missingMgr.CloseAll() })
	_, missingErr := missingMgr.CreateWithTerminal(workDir, pane.ModeAgy, terminal.KindPowerShell, 80, 24)
	if !errors.Is(missingErr, terminal.ErrAgyNotFound) {
		t.Fatalf("missing agy.exe err = %v, want ErrAgyNotFound", missingErr)
	}

	if wslCalled {
		t.Fatal("PowerShell mode must never invoke wsl.exe")
	}
}

// TestPowerShellE2EInteractiveResume verifies interactive `agy.exe -r <convID>` via ConPTY + PowerShell
// when SUPERTER_TEST_RESUME_CONV_ID is provided.
func TestPowerShellE2EInteractiveResume(t *testing.T) {
	convID := strings.TrimSpace(os.Getenv("SUPERTER_TEST_RESUME_CONV_ID"))
	if convID == "" {
		t.Skip("set SUPERTER_TEST_RESUME_CONV_ID to verify interactive agy -r resume")
	}
	sysRoot := os.Getenv("SystemRoot")
	if sysRoot == "" {
		sysRoot = `C:\Windows`
	}
	tmp := t.TempDir()
	workDir := filepath.Join(tmp, "恢复 会话 目录")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	psBackend := terminal.NewPowerShell(terminal.PowerShellConfig{
		PathEnv:         os.Getenv("PATH"),
		LocalAppData:    os.Getenv("LOCALAPPDATA"),
		UserProfile:     os.Getenv("USERPROFILE"),
		ProgramFiles:    os.Getenv("ProgramFiles"),
		ProgramFilesX86: os.Getenv("ProgramFiles(x86)"),
		SystemRoot:      sysRoot,
		KillTree:        killProcessTree,
	})
	reg := terminal.NewRegistry(terminal.KindPowerShell, psBackend)
	hist, err := history.Open(filepath.Join(tmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := hist.Upsert(history.Record{
		Key:      convID,
		ConvID:   convID,
		Name:     "resume-check",
		Dir:      workDir,
		Terminal: string(terminal.KindPowerShell),
	}); err != nil {
		t.Fatal(err)
	}
	ev := newCaptureEvents()
	mgr := pane.New(pane.Deps{
		Start:     pty.Start,
		History:   hist,
		Events:    ev,
		Backends:  reg,
		BaseEnv:   os.Environ(),
		DataDir:   tmp,
		CtrlCWait: 500 * time.Millisecond,
	})
	t.Cleanup(func() { mgr.CloseAll() })

	info, focusExisting, err := mgr.Restore(convID, 100, 30)
	if err != nil || focusExisting {
		t.Fatalf("Restore(%s) = (%+v, %v, %v)", convID, info, focusExisting, err)
	}
	logPath := psBackend.LogPathLocal(tmp, info.ID)
	waitUntil(t, 20*time.Second, "interactive agy -r logs Streaming conversation", func() bool {
		data, err := os.ReadFile(logPath)
		return err == nil && strings.Contains(string(data), "Streaming conversation "+convID)
	})
	data, _ := os.ReadFile(logPath)
	for _, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, convID) {
			t.Logf("resume log: %s", strings.TrimSpace(line))
		}
	}
}
