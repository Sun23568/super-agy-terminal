package terminal

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"superter/internal/paths"
)

const (
	envPaneID       = "SUPERTER_PANE_ID"
	envLogFile      = "SUPERTER_LOG_FILE"
	envStateFile    = "SUPERTER_STATE_FILE"
	envAgyExe       = "SUPERTER_AGY_EXE"
	envResumeConvID = "SUPERTER_RESUME_CONV_ID"
)

// PowerShellConfig configures the native Windows PowerShell terminal backend.
type PowerShellConfig struct {
	PathEnv         string
	LocalAppData    string
	UserProfile     string
	ProgramFiles    string
	ProgramFilesX86 string
	SystemRoot      string
	SkipDir         string // optional WSL shim directory to ignore when searching PATH
	Exists          func(string) bool
	KillTree        func(rootPID uint32) error
	LocateShellFn   func() string
	LocateAgyFn     func() string
}

// PowerShellBackend runs native Windows PowerShell (pwsh.exe preferred, powershell.exe fallback)
// and native Windows agy.exe without wsl.exe, AgentDeck, or /mnt path conversion.
type PowerShellBackend struct {
	cfg PowerShellConfig
}

// NewPowerShell creates a Windows native PowerShell backend.
func NewPowerShell(cfg PowerShellConfig) *PowerShellBackend {
	if cfg.Exists == nil {
		cfg.Exists = regularFileExists
	}
	if cfg.SystemRoot == "" {
		cfg.SystemRoot = `C:\Windows`
	}
	return &PowerShellBackend{cfg: cfg}
}

func (b *PowerShellBackend) Kind() Kind { return KindPowerShell }

func (b *PowerShellBackend) resolveShell() string {
	if b.cfg.LocateShellFn != nil {
		return strings.TrimSpace(b.cfg.LocateShellFn())
	}
	return LocatePowerShell(
		b.cfg.PathEnv,
		b.cfg.ProgramFiles,
		b.cfg.ProgramFilesX86,
		b.cfg.SystemRoot,
		b.cfg.Exists,
	)
}

func (b *PowerShellBackend) resolveAgy() string {
	if b.cfg.LocateAgyFn != nil {
		return strings.TrimSpace(b.cfg.LocateAgyFn())
	}
	return LocateAgyExe(
		b.cfg.PathEnv,
		b.cfg.SkipDir,
		b.cfg.LocalAppData,
		b.cfg.Exists,
	)
}

// ShellPath returns the resolved pwsh.exe or powershell.exe path (empty if missing).
func (b *PowerShellBackend) ShellPath() string { return b.resolveShell() }

// AgyPath returns the resolved native agy.exe path (empty if missing).
func (b *PowerShellBackend) AgyPath() string { return b.resolveAgy() }

func (b *PowerShellBackend) Info() BackendInfo {
	shell := b.resolveShell()
	agy := b.resolveAgy()
	info := BackendInfo{
		Kind:       KindPowerShell,
		Label:      "PowerShell",
		Badge:      "PS",
		PlainLabel: "PowerShell",
		Supported:  true,
		Available:  shell != "",
		AgyReady:   shell != "" && agy != "",
		ShellPath:  shell,
		AgyPath:    agy,
	}
	if shell == "" {
		info.Unavailable = "未找到 pwsh.exe 或 powershell.exe"
	} else if agy == "" {
		info.AgyError = MissingAgyExeMessage(b.cfg.LocalAppData)
	}
	return info
}

// MissingAgyExeMessage builds the user-facing error shown when native agy.exe cannot be found.
func MissingAgyExeMessage(localAppData string) string {
	fallback := `%LOCALAPPDATA%\agy\bin\agy.exe`
	if strings.TrimSpace(localAppData) != "" {
		fallback = paths.JoinWin(localAppData, "agy", "bin", "agy.exe")
	}
	return fmt.Sprintf("未找到原生 agy.exe（已检查 PATH 与 %s）。请安装 Windows 版 Antigravity CLI，或先新建普通 PowerShell 窗格。", fallback)
}

func (b *PowerShellBackend) BuildLaunch(req LaunchRequest) (LaunchSpec, error) {
	shellExe := b.resolveShell()
	if shellExe == "" {
		return LaunchSpec{}, fmt.Errorf("%w：未找到 pwsh.exe 或 powershell.exe", ErrUnavailable)
	}
	agyExe := b.resolveAgy()
	if (req.Mode == LaunchAgy || req.Mode == LaunchResume) && agyExe == "" {
		return LaunchSpec{}, fmt.Errorf("%w：%s", ErrAgyNotFound, MissingAgyExeMessage(b.cfg.LocalAppData))
	}

	logPath := b.LogPathLocal(req.DataDir, req.PaneID)
	statePath := b.StatePathLocal(req.DataDir, req.PaneID)
	env := buildPowerShellEnv(req.BaseEnv, b.cfg.SkipDir, req.PaneID, logPath, statePath, agyExe, req.ConvID)

	var cmdLine string
	switch req.Mode {
	case LaunchAgy:
		cmdLine = buildPowerShellAgyCmd(shellExe, false)
	case LaunchResume:
		if strings.TrimSpace(req.ConvID) == "" {
			cmdLine = buildPowerShellAgyCmd(shellExe, false)
		} else {
			cmdLine = buildPowerShellAgyCmd(shellExe, true)
		}
	default:
		cmdLine = fmt.Sprintf(`"%s" -NoLogo`, shellExe)
	}

	return LaunchSpec{
		CmdLine: cmdLine,
		Dir:     req.Dir,
		Env:     env,
	}, nil
}

// buildPowerShellAgyCmd builds a pure-ASCII PowerShell -Command bootstrap that reads all
// paths and arguments from environment variables, avoiding quoting, space, CJK, and
// ExecutionPolicy issues on both pwsh.exe (PowerShell 7+) and powershell.exe (5.1).
func buildPowerShellAgyCmd(shellExe string, resume bool) string {
	invoke := "agy"
	if resume {
		invoke = "agy -r $env:SUPERTER_RESUME_CONV_ID"
	}
	script := "function global:agy { " +
		"$__st = $env:SUPERTER_STATE_FILE; " +
		"$__lg = $env:SUPERTER_LOG_FILE; " +
		"$__ex = $env:SUPERTER_AGY_EXE; " +
		"if ($__st) { [System.IO.File]::WriteAllText($__st, 'running') }; " +
		"try { if ($__lg) { & $__ex --log-file $__lg @args } else { & $__ex @args } } " +
		"finally { if ($__st) { [System.IO.File]::WriteAllText($__st, 'exited') } } " +
		"}; " + invoke
	return fmt.Sprintf(`"%s" -NoLogo -NoExit -Command "%s"`, shellExe, script)
}

func buildPowerShellEnv(baseEnv []string, skipDir, paneID, logPath, statePath, agyExe, convID string) []string {
	out := make([]string, 0, len(baseEnv)+6)
	agyDir := ""
	if strings.TrimSpace(agyExe) != "" {
		agyDir = dirOfWinPath(agyExe)
	}
	skipNorm := normDir(skipDir)
	seenPath := false

	for _, kv := range baseEnv {
		i := strings.IndexByte(kv, '=')
		if i <= 0 {
			out = append(out, kv)
			continue
		}
		k := kv[:i]
		v := kv[i+1:]
		if strings.EqualFold(k, envPaneID) ||
			strings.EqualFold(k, envLogFile) ||
			strings.EqualFold(k, envStateFile) ||
			strings.EqualFold(k, envAgyExe) ||
			strings.EqualFold(k, envResumeConvID) {
			continue
		}
		if strings.EqualFold(k, "PATH") {
			seenPath = true
			v = sanitizePowerShellPath(v, skipNorm, agyDir)
			kv = k + "=" + v
		}
		out = append(out, kv)
	}
	if !seenPath && agyDir != "" {
		out = append(out, "PATH="+agyDir)
	}
	out = append(out,
		envPaneID+"="+paneID,
		envLogFile+"="+logPath,
		envStateFile+"="+statePath,
	)
	if agyExe != "" {
		out = append(out, envAgyExe+"="+agyExe)
	}
	if strings.TrimSpace(convID) != "" {
		out = append(out, envResumeConvID+"="+strings.TrimSpace(convID))
	}
	return out
}

func sanitizePowerShellPath(pathVal, skipNorm, agyDir string) string {
	parts := strings.Split(pathVal, ";")
	cleaned := make([]string, 0, len(parts)+1)
	agyNorm := normDir(agyDir)
	hasAgyDir := agyNorm == ""
	for _, raw := range parts {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		n := normDir(strings.Trim(trimmed, `"`))
		if skipNorm != "" && n == skipNorm {
			continue
		}
		if !hasAgyDir && n == agyNorm {
			hasAgyDir = true
		}
		cleaned = append(cleaned, raw)
	}
	if !hasAgyDir && agyDir != "" {
		cleaned = append(cleaned, agyDir)
	}
	return strings.Join(cleaned, ";")
}

func (b *PowerShellBackend) LogPathLocal(dataDir, paneID string) string {
	return filepath.Join(dataDir, "panes", paneID+".log")
}

func (b *PowerShellBackend) StatePathLocal(dataDir, paneID string) string {
	return filepath.Join(dataDir, "panes", paneID+".state")
}

func (b *PowerShellBackend) HistoryJSONL() string {
	if strings.TrimSpace(b.cfg.UserProfile) == "" {
		return ""
	}
	return paths.JoinWin(b.cfg.UserProfile, ".gemini", "antigravity-cli", "history.jsonl")
}

func (b *PowerShellBackend) WorkspaceKey(dir string) (string, bool, bool) {
	d := strings.TrimSpace(dir)
	if d == "" {
		return "", true, false
	}
	return d, true, true
}

func (b *PowerShellBackend) BrainRoot() string {
	if strings.TrimSpace(b.cfg.UserProfile) == "" {
		return ""
	}
	return paths.JoinWin(b.cfg.UserProfile, ".gemini", "antigravity-cli", "brain")
}

func (b *PowerShellBackend) AgyProcessNames() []string { return []string{"agy.exe"} }
func (b *PowerShellBackend) GuardPowerShell() bool     { return false }
func (b *PowerShellBackend) UsesWSLPaths() bool        { return false }

func (b *PowerShellBackend) CleanupPane(_ string, _ string, rootPID uint32) error {
	if rootPID > 0 && b.cfg.KillTree != nil {
		return b.cfg.KillTree(rootPID)
	}
	return nil
}

// LocatePowerShell resolves pwsh.exe first (PATH then standard PowerShell 7 locations),
// falling back to powershell.exe (PATH then System32\WindowsPowerShell\v1.0).
func LocatePowerShell(pathEnv, programFiles, programFilesX86, systemRoot string, exists func(string) bool) string {
	if exists == nil {
		exists = regularFileExists
	}
	if found := findInPath(pathEnv, "", "pwsh.exe", exists); found != "" {
		return found
	}
	for _, base := range []string{programFiles, programFilesX86} {
		if strings.TrimSpace(base) == "" {
			continue
		}
		cand := paths.JoinWin(base, "PowerShell", "7", "pwsh.exe")
		if exists(cand) {
			return cand
		}
	}
	if found := findInPath(pathEnv, "", "powershell.exe", exists); found != "" {
		return found
	}
	if strings.TrimSpace(systemRoot) != "" {
		cand := paths.JoinWin(systemRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		if exists(cand) {
			return cand
		}
	}
	return ""
}

// LocateAgyExe searches PATH for agy.exe (skipping skipDir) and falls back to
// %LOCALAPPDATA%\agy\bin\agy.exe. Returns "" if agy.exe cannot be found.
func LocateAgyExe(pathEnv, skipDir, localAppData string, exists func(string) bool) string {
	if exists == nil {
		exists = regularFileExists
	}
	if found := findInPath(pathEnv, skipDir, "agy.exe", exists); found != "" {
		return found
	}
	if strings.TrimSpace(localAppData) != "" {
		cand := paths.JoinWin(localAppData, "agy", "bin", "agy.exe")
		if exists(cand) {
			return cand
		}
	}
	return ""
}

func findInPath(pathEnv, skipDir, exeName string, exists func(string) bool) string {
	skip := normDir(skipDir)
	for _, d := range strings.Split(pathEnv, ";") {
		d = strings.Trim(strings.TrimSpace(d), `"`)
		if d == "" {
			continue
		}
		if skip != "" && normDir(d) == skip {
			continue
		}
		cand := paths.JoinWin(d, exeName)
		if exists(cand) {
			return cand
		}
	}
	return ""
}

func normDir(d string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(d), `\/`))
}

func dirOfWinPath(p string) string {
	p = strings.TrimSpace(p)
	idx := strings.LastIndexAny(p, `\/`)
	if idx <= 0 {
		return ""
	}
	if idx == 2 && p[1] == ':' {
		return p[:3]
	}
	return p[:idx]
}

func regularFileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
