package main

import (
	"context"
	"os"
	"path/filepath"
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

type pidFakeSession struct {
	pid    int
	exitCh chan struct{}
	once   sync.Once
}

func newPIDFakeSession(pid int) *pidFakeSession {
	return &pidFakeSession{pid: pid, exitCh: make(chan struct{})}
}

func (s *pidFakeSession) Read([]byte) (int, error) {
	<-s.exitCh
	return 0, os.ErrClosed
}
func (s *pidFakeSession) Write(p []byte) (int, error) { return len(p), nil }
func (s *pidFakeSession) Resize(int, int) error       { return nil }
func (s *pidFakeSession) PID() int                    { return s.pid }
func (s *pidFakeSession) Wait() (int, error)          { <-s.exitCh; return 0, nil }
func (s *pidFakeSession) Close() error                { s.once.Do(func() { close(s.exitCh) }); return nil }

func TestAppGuardExemptsPowerShellPaneAndGuardsWSLPane(t *testing.T) {
	tmp := t.TempDir()
	workDir := filepath.Join(tmp, "工作 目录")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	hist, err := history.Open(filepath.Join(tmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}

	psBackend := terminal.NewPowerShell(terminal.PowerShellConfig{
		UserProfile:   tmp,
		LocalAppData:  tmp,
		LocateShellFn: func() string { return `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe` },
		LocateAgyFn:   func() string { return `C:\Users\u\AppData\Local\agy\bin\agy.exe` },
	})
	wslBackend := terminal.NewWSL(terminal.WSLConfig{
		CmdExe:    `C:\Windows\System32\cmd.exe`,
		ShimDir:   filepath.Join(tmp, "shim"),
		LogDirWSL: "/mnt/c/tmp/panes",
		BrainRoot: defaultBrainRoot,
	})
	reg := terminal.NewRegistry(terminal.KindPowerShell, psBackend, wslBackend)

	app, statePath := newReadyApp(t, state.State{}, hist)
	app.backends = reg
	app.psBackend = psBackend
	app.wslBackend = wslBackend

	var mu sync.Mutex
	var alerts []map[string]string
	var agyStates []map[string]string
	app.emitFn = func(event string, payload any) {
		mu.Lock()
		defer mu.Unlock()
		switch event {
		case "pane:alert":
			if m, ok := payload.(map[string]string); ok {
				alerts = append(alerts, m)
			}
		case "pane:agy-state":
			if m, ok := payload.(map[string]string); ok {
				agyStates = append(agyStates, m)
			}
		}
	}

	nextPID := 100
	procs := []psguard.Proc{}
	app.snapshotFn = func() ([]psguard.Proc, error) {
		mu.Lock()
		defer mu.Unlock()
		return append([]psguard.Proc(nil), procs...), nil
	}

	app.mgr = pane.New(pane.Deps{
		Start: func(pty.Options) (pty.Session, error) {
			pid := nextPID
			nextPID += 100
			return newPIDFakeSession(pid), nil
		},
		History:    hist,
		Events:     emitter{app},
		Backends:   reg,
		HasProcess: app.hasProcessForPID,
		Follow:     func(ctx context.Context, _ string, _ func(string)) { <-ctx.Done() },
		DataDir:    tmp,
		CtrlCWait:  time.Millisecond,
	})
	t.Cleanup(func() { app.mgr.CloseAll() })

	// Create one PowerShell agy pane (PID 100) and one WSL agy pane (PID 200).
	psPane, err := app.CreatePaneWithTerminal(workDir, string(pane.ModeAgy), "powershell", 80, 24)
	if err != nil {
		t.Fatalf("CreatePaneWithTerminal(powershell) error: %v", err)
	}
	wslPane, err := app.CreatePaneWithTerminal(workDir, string(pane.ModeAgy), "wsl", 80, 24)
	if err != nil {
		t.Fatalf("CreatePaneWithTerminal(wsl) error: %v", err)
	}

	// Snapshot: PowerShell pane runs powershell.exe -> agy.exe -> child powershell.exe (must NOT alert!).
	// WSL pane runs cmd.exe -> wsl.exe (running, no PowerShell yet).
	mu.Lock()
	procs = []psguard.Proc{
		{PID: 100, PPID: 1, Exe: "powershell.exe"},
		{PID: 101, PPID: 100, Exe: "agy.exe"},
		{PID: 102, PPID: 101, Exe: "powershell.exe"},
		{PID: 200, PPID: 1, Exe: "cmd.exe"},
		{PID: 201, PPID: 200, Exe: "wsl.exe"},
	}
	mu.Unlock()

	reported := map[uint32]bool{}
	app.guardOnce(reported)

	mu.Lock()
	if len(alerts) != 0 {
		t.Fatalf("user-opened PowerShell pane must not trigger PowerShell alert, got %+v", alerts)
	}
	if len(agyStates) != 2 {
		t.Fatalf("expected both PS and WSL panes to report running, got %+v", agyStates)
	}
	mu.Unlock()

	// Now PowerShell's agy.exe exits (state file = exited) AND WSL pane spawns unexpected pwsh.exe!
	_ = os.WriteFile(psBackend.StatePathLocal(tmp, psPane.ID), []byte("exited"), 0o644)
	mu.Lock()
	procs = []psguard.Proc{
		{PID: 100, PPID: 1, Exe: "powershell.exe"},
		{PID: 200, PPID: 1, Exe: "cmd.exe"},
		{PID: 201, PPID: 200, Exe: "wsl.exe"},
		{PID: 202, PPID: 200, Exe: "pwsh.exe"},
	}
	mu.Unlock()
	app.guardOnce(reported)

	mu.Lock()
	if len(alerts) != 1 || alerts[0]["id"] != wslPane.ID {
		t.Fatalf("expected exactly 1 alert for WSL pane %s, got %+v", wslPane.ID, alerts)
	}
	sawPSExited := false
	for _, st := range agyStates {
		if st["id"] == psPane.ID && st["state"] == "exited" {
			sawPSExited = true
		}
	}
	mu.Unlock()
	if !sawPSExited {
		t.Fatalf("expected PowerShell pane %s to transition to exited, got %+v", psPane.ID, agyStates)
	}

	// Verify SetDefaultTerminalMode persists to state.json and GetTerminalConfig reflects it.
	cfg, err := app.SetDefaultTerminalMode("wsl")
	if err != nil || cfg.DefaultMode != "wsl" {
		t.Fatalf("SetDefaultTerminalMode(wsl) = (%+v, %v)", cfg, err)
	}
	if saved := state.Load(statePath); saved.TerminalMode != "wsl" {
		t.Fatalf("persisted TerminalMode = %q, want wsl", saved.TerminalMode)
	}

	// Verify transcriptPathFor routes PowerShell panes to local UserProfile brain root and WSL to UNC root.
	psTranscript := app.transcriptPathFor(terminal.KindPowerShell, "conv-ps")
	if !strings.HasPrefix(psTranscript, tmp) || strings.Contains(psTranscript, "wsl.localhost") {
		t.Fatalf("PowerShell transcript path = %q", psTranscript)
	}
	wslTranscript := app.transcriptPathFor(terminal.KindWSL, "conv-wsl")
	if !strings.HasPrefix(wslTranscript, `\\wsl.localhost\AgentDeck`) {
		t.Fatalf("WSL transcript path = %q", wslTranscript)
	}

	// Verify ResolvePaths for PowerShell pane resolves local files and rejects /mnt or POSIX paths.
	localFile := filepath.Join(workDir, "hello.txt")
	if err := os.WriteFile(localFile, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantFile := localFile
	if filepath.Separator == '/' {
		// A Linux runner's /tmp directory is not a valid native PowerShell base path.
		const winDir = `C:\工作 目录`
		wantFile = winDir + `\hello.txt`
		app.paneDirFn = func(id string) (string, bool) { return winDir, id == psPane.ID }
		app.statFn = func(string) (os.FileInfo, error) { return os.Stat(localFile) }
	}
	gotPaths := app.ResolvePaths(psPane.ID, []string{"hello.txt", "/etc/hosts", "/mnt/d/foo.txt"})
	if gotPaths[0] != wantFile || gotPaths[1] != "" || gotPaths[2] != "" {
		t.Fatalf("ResolvePaths(psPane) = %#v, want [%q \"\" \"\"]", gotPaths, wantFile)
	}
}
