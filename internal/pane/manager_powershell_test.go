package pane

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"superter/internal/history"
	"superter/internal/pty"
	"superter/internal/terminal"
)

func TestPowerShellModeLifecycleNoWSLCallsAndLegacyWSLRestore(t *testing.T) {
	dir := t.TempDir()
	h, err := history.Open(filepath.Join(dir, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	psHistoryJSONL := filepath.Join(dir, "ps-history.jsonl")
	wslHistoryJSONL := filepath.Join(dir, "wsl-history.jsonl")
	os.MkdirAll(filepath.Join(dir, "panes"), 0o755)

	var mu sync.Mutex
	var starts []pty.Options
	var sessions []*fakeSession
	var wslKills []string
	var psKills []uint32
	follows := map[string]func(string){}
	nextPID := 100
	now := time.Date(2026, 12, 11, 21, 0, 0, 0, time.UTC)

	pwsh := `C:\Program Files\PowerShell\7\pwsh.exe`
	agyExe := `C:\Users\alice\AppData\Local\agy\bin\agy.exe`
	psBackend := terminal.NewPowerShell(terminal.PowerShellConfig{
		LocalAppData:  `C:\Users\alice\AppData\Local`,
		UserProfile:   dir,
		SkipDir:       `C:\data\shim`,
		LocateShellFn: func() string { return pwsh },
		LocateAgyFn:   func() string { return agyExe },
		KillTree: func(pid uint32) error {
			mu.Lock()
			psKills = append(psKills, pid)
			mu.Unlock()
			return nil
		},
	})
	// Override HistoryJSONL path via UserProfile\.gemini\antigravity-cli\history.jsonl
	psHistoryJSONL = psBackend.HistoryJSONL()
	os.MkdirAll(filepath.Dir(psHistoryJSONL), 0o755)

	wslBackend := terminal.NewWSL(terminal.WSLConfig{
		CmdExe:       cmdExe,
		ShimDir:      `C:\data\shim`,
		LogDirWSL:    "/mnt/c/data/panes",
		HistoryJSONL: wslHistoryJSONL,
		KillInWSL: func(logPathWSL string) error {
			mu.Lock()
			wslKills = append(wslKills, logPathWSL)
			mu.Unlock()
			return nil
		},
	})
	reg := terminal.NewRegistry(terminal.KindPowerShell, psBackend, wslBackend)

	ev := &fakeEvents{exitC: make(chan string, 16)}
	var hasProcExe []string
	mgr := New(Deps{
		Start: func(o pty.Options) (pty.Session, error) {
			mu.Lock()
			defer mu.Unlock()
			s := newFakeSession()
			s.pid = nextPID
			nextPID++
			starts = append(starts, o)
			sessions = append(sessions, s)
			return s, nil
		},
		History:  h,
		Events:   ev,
		Now:      func() time.Time { return now },
		Backends: reg,
		HasProcess: func(pid uint32, exeNames []string) (bool, bool) {
			mu.Lock()
			hasProcExe = append([]string(nil), exeNames...)
			mu.Unlock()
			return false, true
		},
		Follow: func(ctx context.Context, path string, onChange func(string)) {
			mu.Lock()
			follows[path] = onChange
			mu.Unlock()
			<-ctx.Done()
		},
		BaseEnv:   []string{`PATH=C:\data\shim;C:\Windows\System32`},
		DataDir:   dir,
		CtrlCWait: 5 * time.Millisecond,
	})
	t.Cleanup(func() { mgr.CloseAll() })

	// 1. Create PowerShell agy pane in a Chinese + space working directory.
	workDir := `D:\我的 项目\space test`
	info, err := mgr.CreateWithTerminal(workDir, ModeAgy, terminal.KindPowerShell, 100, 30)
	if err != nil {
		t.Fatalf("CreateWithTerminal(powershell, agy) error: %v", err)
	}
	if info.Terminal != string(terminal.KindPowerShell) || info.Mode != string(ModeAgy) {
		t.Fatalf("unexpected info: %+v", info)
	}
	mu.Lock()
	start0 := starts[0]
	mu.Unlock()
	if !strings.Contains(start0.CmdLine, pwsh) || strings.Contains(strings.ToLower(start0.CmdLine), "wsl.exe") {
		t.Fatalf("unexpected PowerShell agy cmdline: %q", start0.CmdLine)
	}
	if start0.Dir != workDir {
		t.Fatalf("Dir = %q, want %q", start0.Dir, workDir)
	}

	// Verify TrackedPanes exempts PowerShell pane from PowerShell guard and checks agy.exe.
	tracked := mgr.TrackedPanes()
	if len(tracked) != 1 || tracked[0].GuardPowerShell || len(tracked[0].AgyProcessNames) != 1 || tracked[0].AgyProcessNames[0] != "agy.exe" {
		t.Fatalf("unexpected TrackedPanes: %+v", tracked)
	}

	// 2. Write a Windows history.jsonl entry and close the pane to verify fallback matching & zero wsl.exe calls.
	now = now.Add(time.Minute)
	entry := `{"display":"hello","timestamp":` + itoa(now.UnixMilli()) + `,"workspace":"d:/我的 项目/space test/","conversationId":"ps-conv-1"}` + "\n"
	if err := os.WriteFile(psHistoryJSONL, []byte(entry), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Close(info.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-ev.exitC:
		if got != info.ID {
			t.Fatalf("exit %q want %q", got, info.ID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for exit")
	}

	mu.Lock()
	if len(wslKills) != 0 {
		t.Fatalf("PowerShell pane close must never call KillInWSL, got %v", wslKills)
	}
	if len(psKills) != 1 || psKills[0] != 100 {
		t.Fatalf("expected PowerShell KillTree(100), got %v", psKills)
	}
	mu.Unlock()

	rec, ok := h.Get("ps-conv-1")
	if !ok || rec.Terminal != string(terminal.KindPowerShell) {
		t.Fatalf("archived PowerShell record = %+v ok=%v", rec, ok)
	}

	// 3. Restore PowerShell record -> resumes via PowerShell with zero KillInWSL calls.
	restored, focused, err := mgr.Restore("ps-conv-1", 100, 30)
	if err != nil || focused {
		t.Fatalf("Restore(ps-conv-1) = (%+v, %v, %v)", restored, focused, err)
	}
	if restored.Terminal != string(terminal.KindPowerShell) {
		t.Fatalf("restored terminal = %q, want powershell", restored.Terminal)
	}
	mu.Lock()
	start1 := starts[len(starts)-1]
	wslKillCountAfterPS := len(wslKills)
	mu.Unlock()
	if v, _ := envGet(start1.Env, "SUPERTER_RESUME_CONV_ID"); v != "ps-conv-1" {
		t.Fatalf("restored resume env = %q, want ps-conv-1", v)
	}
	if wslKillCountAfterPS != 0 {
		t.Fatalf("PowerShell restore must never call KillInWSL, got %d calls", wslKillCountAfterPS)
	}

	// 4. Resume in-place checks agy.exe (not wsl.exe) and keeps PowerShell terminal mode.
	resumed, err := mgr.Resume(restored.ID, 100, 30, false)
	if err != nil {
		t.Fatalf("Resume error: %v", err)
	}
	if resumed.Terminal != string(terminal.KindPowerShell) {
		t.Fatalf("resumed terminal = %q", resumed.Terminal)
	}
	mu.Lock()
	if len(hasProcExe) != 1 || hasProcExe[0] != "agy.exe" {
		t.Fatalf("HasProcess checked %v, want [agy.exe]", hasProcExe)
	}
	if len(wslKills) != 0 {
		t.Fatalf("PowerShell Resume must never call KillInWSL, got %v", wslKills)
	}
	mu.Unlock()

	// 5. Legacy WSL history record (empty Terminal field) restores using WSL backend.
	if err := h.Upsert(history.Record{
		Key:      "legacy-wsl-conv",
		ConvID:   "legacy-wsl-conv",
		Name:     "old-wsl",
		Dir:      `D:\project\legacy`,
		PaneID:   "old-p1",
		Terminal: "", // legacy format
	}); err != nil {
		t.Fatal(err)
	}
	wslRestored, _, err := mgr.Restore("legacy-wsl-conv", 80, 24)
	if err != nil {
		t.Fatalf("Restore(legacy-wsl-conv) error: %v", err)
	}
	if wslRestored.Terminal != string(terminal.KindWSL) {
		t.Fatalf("legacy record restored terminal = %q, want wsl", wslRestored.Terminal)
	}
	mu.Lock()
	lastStart := starts[len(starts)-1]
	if lastStart.CmdLine != cmdExe+" /k agy -r legacy-wsl-conv" {
		t.Fatalf("legacy WSL cmdline = %q", lastStart.CmdLine)
	}
	if len(wslKills) != 1 || wslKills[0] != "/mnt/c/data/panes/old-p1.log" {
		t.Fatalf("legacy WSL restore KillInWSL = %v", wslKills)
	}
	mu.Unlock()
}

func TestPowerShellMissingAgyFailsAgyButAllowsPlain(t *testing.T) {
	dir := t.TempDir()
	h, _ := history.Open(filepath.Join(dir, "history.json"))
	ps5 := `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
	psBackend := terminal.NewPowerShell(terminal.PowerShellConfig{
		LocalAppData:  `C:\Users\bob\AppData\Local`,
		LocateShellFn: func() string { return ps5 },
		LocateAgyFn:   func() string { return "" },
	})
	reg := terminal.NewRegistry(terminal.KindPowerShell, psBackend)
	started := 0
	mgr := New(Deps{
		Start: func(o pty.Options) (pty.Session, error) {
			started++
			return newFakeSession(), nil
		},
		History:  h,
		Backends: reg,
		Follow:   func(ctx context.Context, _ string, _ func(string)) { <-ctx.Done() },
		DataDir:  dir,
	})
	t.Cleanup(func() { mgr.CloseAll() })

	if _, err := mgr.CreateWithTerminal(`D:\work`, ModeAgy, terminal.KindPowerShell, 80, 24); !errors.Is(err, terminal.ErrAgyNotFound) {
		t.Fatalf("missing agy.exe error = %v, want ErrAgyNotFound", err)
	}
	if started != 0 {
		t.Fatalf("PTY must not start when agy.exe is missing, started=%d", started)
	}

	plainInfo, err := mgr.CreateWithTerminal(`D:\work`, ModePlain, terminal.KindPowerShell, 80, 24)
	if err != nil {
		t.Fatalf("plain PowerShell should start even without agy.exe: %v", err)
	}
	if plainInfo.Mode != string(ModePlain) || plainInfo.Terminal != string(terminal.KindPowerShell) {
		t.Fatalf("unexpected plain info: %+v", plainInfo)
	}
}
