package terminal

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func envValue(env []string, key string) (string, bool) {
	for _, kv := range env {
		if i := strings.IndexByte(kv, '='); i > 0 && strings.EqualFold(kv[:i], key) {
			return kv[i+1:], true
		}
	}
	return "", false
}

func TestLocatePowerShellPrefersPwshThenFallsBack(t *testing.T) {
	pwshPath := `C:\Program Files\PowerShell\7\pwsh.exe`
	ps5Path := `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`

	// 1. pwsh.exe on PATH wins over powershell.exe even when powershell.exe comes earlier on PATH.
	existsBoth := func(p string) bool {
		return p == ps5Path || p == pwshPath
	}
	got := LocatePowerShell(
		`C:\Windows\System32\WindowsPowerShell\v1.0;C:\Program Files\PowerShell\7`,
		`C:\Program Files`,
		`C:\Program Files (x86)`,
		`C:\Windows`,
		existsBoth,
	)
	if got != pwshPath {
		t.Fatalf("got %q, want %q", got, pwshPath)
	}

	// 2. pwsh.exe in standard Program Files install dir wins even when absent from PATH.
	got = LocatePowerShell(
		`C:\Windows\System32\WindowsPowerShell\v1.0`,
		`C:\Program Files`,
		`C:\Program Files (x86)`,
		`C:\Windows`,
		existsBoth,
	)
	if got != pwshPath {
		t.Fatalf("got %q, want %q", got, pwshPath)
	}

	// 3. When pwsh.exe is absent, fall back to powershell.exe.
	existsOnlyPS5 := func(p string) bool { return p == ps5Path }
	got = LocatePowerShell(
		`C:\Windows\System32\WindowsPowerShell\v1.0`,
		`C:\Program Files`,
		`C:\Program Files (x86)`,
		`C:\Windows`,
		existsOnlyPS5,
	)
	if got != ps5Path {
		t.Fatalf("got %q, want %q", got, ps5Path)
	}

	// 4. Even if PATH is empty, fall back to SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe.
	got = LocatePowerShell("", `C:\Program Files`, `C:\Program Files (x86)`, `C:\Windows`, existsOnlyPS5)
	if got != ps5Path {
		t.Fatalf("got %q, want %q", got, ps5Path)
	}

	// 5. Missing both returns empty string.
	got = LocatePowerShell(`C:\Tools`, `C:\Program Files`, `C:\Program Files (x86)`, `C:\Windows`, func(string) bool { return false })
	if got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestLocateAgyExePathThenLocalAppDataFallback(t *testing.T) {
	pathAgy := `D:\tools\bin\agy.exe`
	localAgy := `C:\Users\alice\AppData\Local\agy\bin\agy.exe`
	shimAgy := `C:\Users\alice\AppData\Local\superTer\shim\agy.exe`

	// 1. Skips shimDir and prefers PATH agy.exe.
	got := LocateAgyExe(
		`C:\Users\alice\AppData\Local\superTer\shim;D:\tools\bin`,
		`C:\Users\alice\AppData\Local\superTer\shim\`,
		`C:\Users\alice\AppData\Local`,
		func(p string) bool { return p == shimAgy || p == pathAgy || p == localAgy },
	)
	if got != pathAgy {
		t.Fatalf("got %q, want %q", got, pathAgy)
	}

	// 2. Falls back to %LOCALAPPDATA%\agy\bin\agy.exe when not in PATH.
	got = LocateAgyExe(
		`C:\Windows\System32`,
		`C:\Users\alice\AppData\Local\superTer\shim`,
		`C:\Users\alice\AppData\Local`,
		func(p string) bool { return p == localAgy },
	)
	if got != localAgy {
		t.Fatalf("got %q, want %q", got, localAgy)
	}

	// 3. Returns empty string when neither exists.
	got = LocateAgyExe(
		`C:\Windows\System32`,
		`C:\Users\alice\AppData\Local\superTer\shim`,
		`C:\Users\alice\AppData\Local`,
		func(string) bool { return false },
	)
	if got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestPowerShellBackendLaunchAndNoWSLArtifacts(t *testing.T) {
	pwsh := `C:\Program Files\PowerShell\7\pwsh.exe`
	agyExe := `C:\Users\测试 用户\AppData\Local\agy\bin\agy.exe`
	shimDir := `C:\Users\测试 用户\AppData\Local\superTer\shim`
	dataDir := `C:\Users\测试 用户\AppData\Local\superTer`
	workDir := `D:\我的 项目\space test`

	var killedPID uint32
	b := NewPowerShell(PowerShellConfig{
		PathEnv:       shimDir + `;C:\Windows\System32`,
		LocalAppData:  `C:\Users\测试 用户\AppData\Local`,
		UserProfile:   `C:\Users\测试 用户`,
		SkipDir:       shimDir,
		Exists:        func(p string) bool { return p == pwsh || p == agyExe },
		LocateShellFn: func() string { return pwsh },
		LocateAgyFn:   func() string { return agyExe },
		KillTree: func(pid uint32) error {
			killedPID = pid
			return nil
		},
	})

	if b.GuardPowerShell() {
		t.Fatal("PowerShell backend must not trigger PowerShell guard")
	}
	if b.UsesWSLPaths() {
		t.Fatal("PowerShell backend must not use WSL paths")
	}
	if got := b.AgyProcessNames(); len(got) != 1 || got[0] != "agy.exe" {
		t.Fatalf("AgyProcessNames = %v, want [agy.exe]", got)
	}

	// Plain PowerShell launch
	plainSpec, err := b.BuildLaunch(LaunchRequest{
		PaneID:  "p1",
		Mode:    LaunchPlain,
		Dir:     workDir,
		DataDir: dataDir,
		BaseEnv: []string{"PATH=" + shimDir + `;C:\Windows\System32`},
	})
	if err != nil {
		t.Fatalf("plain BuildLaunch error: %v", err)
	}
	if plainSpec.CmdLine != `"`+pwsh+`" -NoLogo` {
		t.Fatalf("plain CmdLine = %q", plainSpec.CmdLine)
	}
	if plainSpec.Dir != workDir {
		t.Fatalf("plain Dir = %q, want %q", plainSpec.Dir, workDir)
	}
	if p, _ := envValue(plainSpec.Env, "PATH"); strings.Contains(strings.ToLower(p), strings.ToLower(shimDir)) {
		t.Fatalf("PowerShell PATH must strip WSL shimDir, got %q", p)
	} else if !strings.Contains(p, `C:\Users\测试 用户\AppData\Local\agy\bin`) {
		t.Fatalf("PowerShell PATH should include fallback agy dir, got %q", p)
	}

	// Agy PowerShell launch
	agySpec, err := b.BuildLaunch(LaunchRequest{
		PaneID:  "p2",
		Mode:    LaunchAgy,
		Dir:     workDir,
		DataDir: dataDir,
		BaseEnv: []string{`PATH=C:\Windows\System32`},
	})
	if err != nil {
		t.Fatalf("agy BuildLaunch error: %v", err)
	}
	for _, forbidden := range []string{"wsl.exe", "AgentDeck", "/mnt/", "agy.cmd"} {
		if strings.Contains(strings.ToLower(agySpec.CmdLine), strings.ToLower(forbidden)) {
			t.Fatalf("agy CmdLine must not contain %q: %s", forbidden, agySpec.CmdLine)
		}
	}
	if v, _ := envValue(agySpec.Env, "SUPERTER_AGY_EXE"); v != agyExe {
		t.Fatalf("SUPERTER_AGY_EXE = %q, want %q", v, agyExe)
	}
	wantLog := filepath.Join(dataDir, "panes", "p2.log")
	if v, _ := envValue(agySpec.Env, "SUPERTER_LOG_FILE"); v != wantLog {
		t.Fatalf("SUPERTER_LOG_FILE = %q, want %q", v, wantLog)
	}

	// Resume PowerShell launch
	resSpec, err := b.BuildLaunch(LaunchRequest{
		PaneID:  "p3",
		Mode:    LaunchResume,
		Dir:     workDir,
		ConvID:  "conv-123",
		DataDir: dataDir,
		BaseEnv: []string{`PATH=C:\Windows\System32`},
	})
	if err != nil {
		t.Fatalf("resume BuildLaunch error: %v", err)
	}
	if !strings.Contains(resSpec.CmdLine, "agy -r $env:SUPERTER_RESUME_CONV_ID") {
		t.Fatalf("resume CmdLine missing -r invocation: %s", resSpec.CmdLine)
	}
	if v, _ := envValue(resSpec.Env, "SUPERTER_RESUME_CONV_ID"); v != "conv-123" {
		t.Fatalf("SUPERTER_RESUME_CONV_ID = %q, want conv-123", v)
	}

	// WorkspaceKey returns native Windows path with case-insensitive match
	wk, ci, ok := b.WorkspaceKey(workDir)
	if !ok || !ci || wk != workDir {
		t.Fatalf("WorkspaceKey = (%q, %v, %v), want (%q, true, true)", wk, ci, ok, workDir)
	}

	// Cleanup uses KillTree and never WSL
	if err := b.CleanupPane(dataDir, "p2", 4242); err != nil {
		t.Fatalf("CleanupPane error: %v", err)
	}
	if killedPID != 4242 {
		t.Fatalf("killedPID = %d, want 4242", killedPID)
	}
}

func TestPowerShellBackendMissingAgyPrompt(t *testing.T) {
	ps5 := `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
	b := NewPowerShell(PowerShellConfig{
		LocalAppData:  `C:\Users\bob\AppData\Local`,
		LocateShellFn: func() string { return ps5 },
		LocateAgyFn:   func() string { return "" },
	})

	// Plain PowerShell still succeeds when agy.exe is missing.
	if _, err := b.BuildLaunch(LaunchRequest{PaneID: "p1", Mode: LaunchPlain, Dir: `D:\work`, DataDir: `C:\data`}); err != nil {
		t.Fatalf("plain PowerShell should still launch when agy.exe is missing: %v", err)
	}

	// Agy and resume return actionable ErrAgyNotFound mentioning PATH and %LOCALAPPDATA%\agy\bin\agy.exe.
	for _, m := range []LaunchMode{LaunchAgy, LaunchResume} {
		_, err := b.BuildLaunch(LaunchRequest{PaneID: "p2", Mode: m, Dir: `D:\work`, ConvID: "c1", DataDir: `C:\data`})
		if !errors.Is(err, ErrAgyNotFound) {
			t.Fatalf("mode %s err = %v, want ErrAgyNotFound", m, err)
		}
		if !strings.Contains(err.Error(), "PATH") || !strings.Contains(err.Error(), `C:\Users\bob\AppData\Local\agy\bin\agy.exe`) {
			t.Fatalf("mode %s error should mention PATH and fallback path: %v", m, err)
		}
	}

	info := b.Info()
	if !info.Available || info.AgyReady || info.AgyError == "" {
		t.Fatalf("unexpected BackendInfo: %+v", info)
	}
}

func TestWSLBackendCompatibility(t *testing.T) {
	var killedWSL string
	b := NewWSL(WSLConfig{
		CmdExe:       `C:\Windows\System32\cmd.exe`,
		ShimDir:      `C:\data\shim`,
		LogDirWSL:    "/mnt/c/data/panes",
		HistoryJSONL: `\\wsl.localhost\AgentDeck\home\agentdeck\.gemini\antigravity-cli\history.jsonl`,
		BrainRoot:    `\\wsl.localhost\AgentDeck\home\agentdeck\.gemini\antigravity-cli\brain`,
		KillInWSL: func(logPathWSL string) error {
			killedWSL = logPathWSL
			return nil
		},
	})
	if !b.GuardPowerShell() || !b.UsesWSLPaths() {
		t.Fatalf("WSL backend flags unexpected: guard=%v wslPaths=%v", b.GuardPowerShell(), b.UsesWSLPaths())
	}

	spec, err := b.BuildLaunch(LaunchRequest{
		PaneID:  "p1",
		Mode:    LaunchAgy,
		Dir:     `D:\project\superTer`,
		DataDir: `C:\data`,
		BaseEnv: []string{`Path=C:\Windows`},
	})
	if err != nil {
		t.Fatal(err)
	}
	if spec.CmdLine != `C:\Windows\System32\cmd.exe /k agy` {
		t.Fatalf("WSL agy cmdLine = %q", spec.CmdLine)
	}
	if v, _ := envValue(spec.Env, "PATH"); !strings.HasPrefix(v, `C:\data\shim;C:\Windows`) {
		t.Fatalf("WSL PATH = %q", v)
	}
	wk, ci, ok := b.WorkspaceKey(`D:\project\superTer`)
	if !ok || ci || wk != "/mnt/d/project/superTer" {
		t.Fatalf("WSL WorkspaceKey = (%q, %v, %v)", wk, ci, ok)
	}
	_ = b.CleanupPane(`C:\data`, "p1", 100)
	if killedWSL != "/mnt/c/data/panes/p1.log" {
		t.Fatalf("killedWSL = %q", killedWSL)
	}
}

func TestResolveDefaultKind(t *testing.T) {
	ps := NewPowerShell(PowerShellConfig{})
	wsl := NewWSL(WSLConfig{})
	reg := NewRegistry(KindPowerShell, ps, wsl)

	if got := ResolveDefaultKind("wsl", reg, true, true); got != KindWSL {
		t.Fatalf("saved wsl got %q", got)
	}
	if got := ResolveDefaultKind("powershell", reg, false, true); got != KindPowerShell {
		t.Fatalf("saved powershell got %q", got)
	}
	if got := ResolveDefaultKind("", reg, true, false); got != KindPowerShell {
		t.Fatalf("native agy only got %q", got)
	}
	if got := ResolveDefaultKind("", reg, false, true); got != KindWSL {
		t.Fatalf("wsl agy only got %q", got)
	}
	if got := ResolveDefaultKind("", reg, false, false); got != KindPowerShell {
		t.Fatalf("neither agy got %q, want powershell", got)
	}
}
