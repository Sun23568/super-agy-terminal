package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"superter/internal/autotitle"
	"superter/internal/clipimg"
	"superter/internal/filelink"
	"superter/internal/gitinfo"
	"superter/internal/history"
	"superter/internal/palette"
	"superter/internal/pane"
	"superter/internal/paths"
	"superter/internal/perm"
	"superter/internal/psguard"
	"superter/internal/shim"
	"superter/internal/state"
	"superter/internal/terminal"
	"superter/internal/updater"
	"superter/internal/usage"
)

const wslDistro = "AgentDeck"
const historyJSONL = `\\wsl.localhost\AgentDeck\home\agentdeck\.gemini\antigravity-cli\history.jsonl`
const defaultBrainRoot = `\\wsl.localhost\AgentDeck\home\agentdeck\.gemini\antigravity-cli\brain`
const defaultHooksJSON = `\\wsl.localhost\AgentDeck\home\agentdeck\.gemini\config\hooks.json`

const (
	gitPollInterval       = 5 * time.Second
	gitReadTimeout        = 500 * time.Millisecond
	defaultHeadRetryDelay = 30 * time.Millisecond
	pathCacheTTL          = 30 * time.Second
	pathStatTimeout       = 300 * time.Millisecond
	usageFetchTimeout     = 25 * time.Second
	autoTitlePollInterval = 2 * time.Second
	preferredTitleModel   = "gemini-4-carbon-low"
)

type gitCacheEntry struct {
	gen          uint64
	dir          string
	gitDir       string
	mode         string // "auto" (default) or "manual"
	pinnedGitDir string
	tracker      gitinfo.TranscriptState
	branch       string
	worktree     string
	isWorktree   bool
	manual       bool
	hasWorktrees bool
	refreshed    bool // true once an explicit RefreshGit has completed for this pane
}

// GitWorktreeItem represents one selectable working tree in a pane's repository.
type GitWorktreeItem struct {
	Path      string `json:"path"`
	GitDir    string `json:"gitDir"`
	Branch    string `json:"branch"`
	IsMain    bool   `json:"isMain"`
	IsStartup bool   `json:"isStartup"`
	Active    bool   `json:"active"`
}

// GitWorktreeList describes the worktree tracking mode and available targets for a pane.
type GitWorktreeList struct {
	Mode          string            `json:"mode"`
	ActiveGitDir  string            `json:"activeGitDir"`
	StartupGitDir string            `json:"startupGitDir"`
	CanAuto       bool              `json:"canAuto"`
	Items         []GitWorktreeItem `json:"items"`
}

type pathCacheKey struct {
	paneID  string
	winPath string
}

type pathCacheEntry struct {
	exists    bool
	expiresAt time.Time
}

type App struct {
	ctx            context.Context
	mgr            *pane.Manager
	hist           *history.Store
	statePath      string
	stMu           sync.Mutex
	st             state.State
	startErr       error
	ready          chan struct{} // closed when startup finished; bindings wait on it
	closeMu        sync.Mutex
	closeGuard     bool
	closeRequested time.Time
	closeApproved  bool
	plainBusy      map[string]bool // owned by the guard loop

	emitFn             func(event string, payload any)
	findGitDirFn       func(dir string) (string, error)
	readBranchFn       func(gitDir string) (string, error)
	listWorktreesFn    func(dir string) (string, []gitinfo.Worktree, error)
	updateTranscriptFn func(st *gitinfo.TranscriptState, convID, transcriptPath, mainRoot string, worktrees []gitinfo.Worktree) (string, error)
	brainRoot          string
	headRetryDelay     time.Duration
	gitTimeout         time.Duration
	gitMu              sync.Mutex
	gitCache           map[string]gitCacheEntry

	paneDirFn   func(paneID string) (string, bool)
	statFn      func(winPath string) (os.FileInfo, error)
	nowFn       func() time.Time
	openURLFn   func(u string) error
	statTimeout time.Duration
	pathMu      sync.Mutex
	pathCache   map[pathCacheKey]pathCacheEntry

	clipDir      string
	clipToWSLFn  func(string) (string, error)
	snapshotFn   func() ([]psguard.Proc, error)
	cmdExe       string
	realAgy      string
	nativeAgy    string
	backends     *terminal.Registry
	psBackend    *terminal.PowerShellBackend
	wslBackend   *terminal.WSLBackend
	usageTimeout time.Duration
	runUsageFn   func(ctx context.Context) ([]byte, error)
	titleWorkDir string
	titleSched   *autotitle.Scheduler
	runTitleFn   func(ctx context.Context, prompt string) ([]byte, error)

	updateMu            sync.Mutex
	updateClient        *updater.Client
	updateCheck         *updater.CheckResult
	updateStaged        string
	updateDownloading   bool
	updateLastNotified  string
	updateCheckDelay    time.Duration
	updateCheckInterval time.Duration
	selfExeFn           func() (string, error)
	quitFn              func()
	prepareHlpFn        func(src, dst string) (string, error)
	launchHlpFn         func(hlp, dst, staged string, pid int) error
}

// TerminalConfig describes the active default terminal mode and all registered backends for the UI.
type TerminalConfig struct {
	DefaultMode string                 `json:"defaultMode"`
	Backends    []terminal.BackendInfo `json:"backends"`
}

type RestoreResult struct {
	Pane          pane.Info `json:"pane"`
	FocusExisting bool      `json:"focusExisting"`
}

type ChangeDirResult struct {
	Pane    pane.Info `json:"pane"`
	Changed bool      `json:"changed"`
}

type ResumeResult struct {
	Pane           pane.Info `json:"pane"`
	AlreadyRunning bool      `json:"alreadyRunning"`
}

func NewApp() *App { return &App{ready: make(chan struct{})} }

func (a *App) emit(event string, payload any) {
	if a.emitFn != nil {
		a.emitFn(event, payload)
	}
}

type emitter struct{ a *App }

func (e emitter) Data(id string, data []byte) {
	e.a.emit("pane:data", map[string]string{"id": id, "data": base64.StdEncoding.EncodeToString(data)})
}
func (e emitter) Exit(id string) {
	e.a.forgetGit(id)
	e.a.forgetPaths(id)
	e.a.forgetAutoTitle(id)
	e.a.emit("pane:exit", map[string]string{"id": id})
}
func (e emitter) Conv(id, convID string) {
	e.a.emit("pane:conv", map[string]string{"id": id, "convId": convID})
	e.a.onAutoTitleConv(id, convID)
	if e.a.mgr != nil {
		go e.a.RefreshGit(id)
	}
}
func (e emitter) Restarted(info pane.Info, reason string) {
	e.a.emit("pane:restarted", map[string]any{"pane": info, "reason": reason})
}
func (e emitter) AgyState(id string, state pane.AgyState) {
	e.a.emit("pane:agy-state", map[string]string{"id": id, "state": string(state)})
}
func (e emitter) Renamed(id, name string) {
	e.a.emit("pane:renamed", map[string]string{"id": id, "name": name})
}
func (e emitter) PermissionPolicy(id, policy string) {
	e.a.emit("pane:permission-policy", map[string]string{"id": id, "policy": policy})
}

func (a *App) alert(id, msg string) {
	a.emit("pane:alert", map[string]string{"id": id, "message": msg})
}

func (a *App) startup(ctx context.Context) {
	defer close(a.ready)
	a.ctx = ctx
	a.emitFn = func(event string, payload any) {
		runtime.EventsEmit(ctx, event, payload)
	}
	dataDir := paths.DataDir()
	panesDir := filepath.Join(dataDir, "panes")
	shimDir := filepath.Join(dataDir, "shim")
	a.clipDir = filepath.Join(dataDir, "clipboard")
	a.titleWorkDir = filepath.Join(dataDir, "titletmp")
	os.MkdirAll(panesDir, 0o755)
	os.MkdirAll(a.titleWorkDir, 0o755)
	go func(dir string) {
		_ = clipimg.Cleanup(dir, a.now(), clipimg.DefaultMaxAge, clipimg.DefaultMaxFiles)
	}(a.clipDir)
	a.statePath = filepath.Join(dataDir, "state.json")
	loadedState, stateErr := state.LoadWithErr(a.statePath)
	a.st = loadedState

	var corrupt error
	h, err := history.Open(filepath.Join(dataDir, "history.json"))
	if errors.Is(err, history.ErrCorrupt) {
		corrupt = err
	} else if err != nil {
		a.startErr = err
	}
	a.hist = h
	a.seedRecentDirs()

	sysRoot := os.Getenv("SystemRoot")
	if sysRoot == "" {
		sysRoot = `C:\Windows`
	}
	a.cmdExe = filepath.Join(sysRoot, "System32", "cmd.exe")

	var wslInitErr error
	var logDirWSL string
	dataWSL, err := paths.WinToWSL(dataDir)
	if err != nil {
		wslInitErr = fmt.Errorf("数据目录无法换算为 WSL 路径: %w", err)
	} else {
		logDirWSL = dataWSL + "/panes"
	}
	fallback := filepath.Join(os.Getenv("LOCALAPPDATA"), `agy\launch\agy.cmd`)
	realAgy := shim.LocateAgy(os.Getenv("PATH"), shimDir, fallback, fileExists)
	if wslInitErr == nil {
		if _, err := shim.Install(shimDir, realAgy, logDirWSL); err != nil {
			wslInitErr = fmt.Errorf("写入 agy 垫片失败: %w", err)
		}
	}
	a.realAgy = realAgy

	a.psBackend = terminal.NewPowerShell(terminal.PowerShellConfig{
		PathEnv:         os.Getenv("PATH"),
		LocalAppData:    os.Getenv("LOCALAPPDATA"),
		UserProfile:     os.Getenv("USERPROFILE"),
		ProgramFiles:    os.Getenv("ProgramFiles"),
		ProgramFilesX86: os.Getenv("ProgramFiles(x86)"),
		SystemRoot:      sysRoot,
		SkipDir:         shimDir,
		Exists:          fileExists,
		KillTree:        killProcessTree,
	})
	a.nativeAgy = a.psBackend.AgyPath()
	a.wslBackend = terminal.NewWSL(terminal.WSLConfig{
		CmdExe:       a.cmdExe,
		ShimDir:      shimDir,
		LogDirWSL:    logDirWSL,
		HistoryJSONL: historyJSONL,
		BrainRoot:    defaultBrainRoot,
		RealAgyCmd:   realAgy,
		InitErr:      wslInitErr,
		Exists:       fileExists,
		KillInWSL:    func(p string) error { return killInWSL(sysRoot, wslDistro, p) },
	})
	a.backends = terminal.NewRegistry(terminal.KindPowerShell, a.psBackend, a.wslBackend)

	var permHookWarn string
	wslReady := a.wslBackend.Info().AgyReady
	if wslReady {
		if _, err := perm.InstallHookScript(shimDir); err != nil {
			permHookWarn = fmt.Sprintf("写入权限钩子脚本失败：%v", err)
		} else {
			hookWSL := perm.HookScriptPathWSL(dataWSL + "/shim")
			if _, err := perm.EnsureHooksConfig(defaultHooksJSON, hookWSL); err != nil {
				permHookWarn = fmt.Sprintf("注册权限钩子配置失败：%v", err)
			}
		}
	}

	a.stMu.Lock()
	savedMode := a.st.TerminalMode
	a.stMu.Unlock()
	defaultKind := terminal.ResolveDefaultKind(
		savedMode,
		a.backends,
		a.psBackend.Info().AgyReady,
		wslReady,
	)
	_ = a.backends.SetDefault(defaultKind)

	a.mgr = pane.New(pane.Deps{
		Start:        ptyStart,
		History:      h,
		Events:       emitter{a},
		Now:          time.Now,
		Backends:     a.backends,
		HasProcess:   a.hasProcessForPID,
		KillInWSL:    func(p string) error { return killInWSL(sysRoot, wslDistro, p) },
		HasWSL:       a.hasWSLForPID,
		CmdExe:       a.cmdExe,
		BaseEnv:      os.Environ(),
		ShimDir:      shimDir,
		DataDir:      dataDir,
		LogDirWSL:    logDirWSL,
		HistoryJSONL: historyJSONL,
		CtrlCWait:    2 * time.Second,
	})

	go func() {
		time.Sleep(1500 * time.Millisecond) // let the frontend subscribe
		if corrupt != nil {
			a.alert("", "历史文件损坏，已备份："+corrupt.Error())
		}
		if stateErr != nil {
			a.alert("", "配置文件异常，已按默认加载："+stateErr.Error())
		}
		if a.startErr != nil {
			a.alert("", a.startErr.Error())
		}
		if permHookWarn != "" {
			a.alert("", permHookWarn)
		}
		if updErr := a.consumeUpdateErrLog(); updErr != "" {
			a.alert("", "上次自动更新未完成："+updErr)
		}
	}()
	go a.guard()
	go a.pollGit()
	a.initAutoTitle()
	go a.titleSched.Run(a.ctx, autoTitlePollInterval)
	a.startBackgroundUpdateCheck()
}

func (a *App) initAutoTitle() {
	a.titleSched = autotitle.NewScheduler(autotitle.SchedulerConfig{
		Candidates: func() []autotitle.Candidate {
			if a.mgr == nil {
				return nil
			}
			src := a.mgr.AutoTitleCandidates()
			out := make([]autotitle.Candidate, 0, len(src))
			for _, c := range src {
				out = append(out, autotitle.Candidate{
					PaneID:         c.PaneID,
					ConvID:         c.ConvID,
					Terminal:       c.Terminal,
					AutoTitleCount: c.AutoTitleCount,
				})
			}
			return out
		},
		TranscriptPath: a.transcriptPath,
		TranscriptPathFor: func(c autotitle.Candidate) string {
			return a.transcriptPathFor(terminal.NormalizeKind(c.Terminal), c.ConvID)
		},
		Summarize: func(ctx context.Context, prompt string) ([]byte, error) {
			if a.runTitleFn != nil {
				return a.runTitleFn(ctx, prompt)
			}
			return a.runAgyTitleFor(ctx, "", prompt)
		},
		SummarizeFor: func(ctx context.Context, c autotitle.Candidate, prompt string) ([]byte, error) {
			if a.runTitleFn != nil {
				return a.runTitleFn(ctx, prompt)
			}
			return a.runAgyTitleFor(ctx, terminal.NormalizeKind(c.Terminal), prompt)
		},
		Apply: func(paneID, convID, title string, turnCount int) bool {
			if a.mgr == nil {
				return false
			}
			return a.mgr.AutoRename(paneID, convID, title, turnCount)
		},
		Now: a.now,
	})
}

func (a *App) notifyAutoTitle() {
	if a.titleSched != nil {
		a.titleSched.Notify()
	}
}

func (a *App) onAutoTitleConv(id, convID string) {
	if a.titleSched != nil {
		a.titleSched.OnConv(id, convID)
	}
}

func (a *App) forgetAutoTitle(id string) {
	if a.titleSched != nil {
		a.titleSched.ForgetPane(id)
	}
}

func isModelSelectionError(out []byte, err error) bool {
	var combined strings.Builder
	if err != nil {
		combined.WriteString(err.Error())
		combined.WriteByte('\n')
	}
	if len(out) > 0 {
		combined.Write(out)
	}
	s := strings.ToLower(combined.String())
	return strings.Contains(s, "invalid model") || strings.Contains(s, "unknown model") || strings.Contains(s, "model not found")
}

func (a *App) snapshotProcs() ([]psguard.Proc, error) {
	if a.snapshotFn != nil {
		return a.snapshotFn()
	}
	return psguard.Snapshot()
}

func (a *App) hasWSLForPID(pid uint32) (bool, bool) {
	return a.hasProcessForPID(pid, []string{"wsl.exe"})
}

func (a *App) hasProcessForPID(pid uint32, exeNames []string) (bool, bool) {
	procs, err := a.snapshotProcs()
	if err != nil || len(procs) == 0 {
		return false, false
	}
	return psguard.HasAnyDescendant(procs, []uint32{pid}, exeNames)[pid], true
}

func (a *App) guard() {
	reported := map[uint32]bool{}
	t := time.NewTicker(1 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-t.C:
		}
		a.guardOnce(reported)
	}
}

func (a *App) guardOnce(reported map[uint32]bool) {
	if a.mgr == nil {
		return
	}
	tracked := a.mgr.TrackedPanes()
	if len(tracked) == 0 {
		a.plainBusy = nil
		return
	}
	procs, err := a.snapshotProcs()
	snapshotOK := err == nil && len(procs) > 0
	if snapshotOK {
		pidToPane := make(map[uint32]string, len(tracked))
		guardRoots := make([]uint32, 0, len(tracked))
		for _, tp := range tracked {
			pidToPane[tp.PID] = tp.PaneID
			if tp.GuardPowerShell {
				guardRoots = append(guardRoots, tp.PID)
			}
		}
		// A silent external command can still be running in a plain shell.
		busy := make(map[string]bool)
		for _, proc := range procs {
			id, child := pidToPane[proc.PPID]
			if child && !strings.EqualFold(proc.Exe, "conhost.exe") && !strings.EqualFold(proc.Exe, "OpenConsole.exe") {
				busy[id] = true
			}
		}
		for _, tp := range tracked {
			if tp.Mode == string(pane.ModePlain) && busy[tp.PaneID] != a.plainBusy[tp.PaneID] {
				a.emit("pane:command-running", map[string]any{"id": tp.PaneID, "running": busy[tp.PaneID]})
			}
		}
		a.plainBusy = busy
		if len(guardRoots) > 0 {
			for root, bad := range psguard.FindForbidden(procs, guardRoots) {
				for _, p := range bad {
					if reported[p.PID] {
						continue
					}
					reported[p.PID] = true
					a.alert(pidToPane[root], fmt.Sprintf("检测到 PowerShell 进程被启动：%s (PID %d)", p.Exe, p.PID))
				}
			}
		}

		// Group open agy panes by their mode-specific process names so one snapshot checks all modes.
		groups := map[string]struct {
			names []string
			roots []uint32
		}{}
		for _, tp := range tracked {
			if tp.Mode != string(pane.ModeAgy) || len(tp.AgyProcessNames) == 0 {
				continue
			}
			key := strings.ToLower(strings.Join(tp.AgyProcessNames, "\x00"))
			g := groups[key]
			g.names = tp.AgyProcessNames
			g.roots = append(g.roots, tp.PID)
			groups[key] = g
		}
		hasAgy := make(map[uint32]bool, len(tracked))
		for _, g := range groups {
			for pid, alive := range psguard.HasAnyDescendant(procs, g.roots, g.names) {
				if alive {
					hasAgy[pid] = true
				}
			}
		}
		a.mgr.UpdateAgyLiveness(hasAgy, true)
		return
	}
	a.mgr.UpdateAgyLiveness(nil, false)
}

func (a *App) beforeClose(ctx context.Context) bool {
	a.wait()
	a.closeMu.Lock()
	if a.closeGuard && !a.closeApproved {
		if a.closeRequested.IsZero() {
			a.closeRequested = time.Now()
			a.closeMu.Unlock()
			a.emit("app:closing", nil)
			return true
		}
		// A second close after an unresponsive WebView still offers a way out.
		pending := time.Since(a.closeRequested) < 10*time.Second
		a.closeMu.Unlock()
		if pending {
			return true
		}
		choice, err := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
			Type: runtime.QuestionDialog, Title: "退出 superTer",
			Message: "还有未完成的关闭请求。强制退出会中断所有终端，是否继续？",
			Buttons: []string{"Yes", "No"}, DefaultButton: "No", CancelButton: "No",
		})
		if err != nil || choice != "Yes" {
			a.ResolveClose(false)
			return true
		}
	} else {
		a.closeMu.Unlock()
	}
	if a.mgr != nil {
		a.mgr.CloseAll()
	}
	return false
}

// EnableCloseGuard is called only after the frontend has installed its save handler.
func (a *App) EnableCloseGuard() {
	a.closeMu.Lock()
	defer a.closeMu.Unlock()
	a.closeGuard = true
}

func (a *App) ResolveClose(approve bool) {
	a.closeMu.Lock()
	if a.closeRequested.IsZero() {
		a.closeMu.Unlock()
		return
	}
	a.closeRequested = time.Time{}
	a.closeApproved = approve
	a.closeMu.Unlock()
	if approve {
		runtime.Quit(a.ctx)
	}
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// ---- bindings (each waits until startup has initialised the manager) ----

func (a *App) wait() { <-a.ready }

func (a *App) lastDir() string {
	a.stMu.Lock()
	defer a.stMu.Unlock()
	return a.st.LastDir
}

func (a *App) seedRecentDirs() {
	a.stMu.Lock()
	if a.st.SeededFromHistory {
		a.stMu.Unlock()
		return
	}
	lastDir := a.st.LastDir
	a.stMu.Unlock()

	var seeds []string
	if lastDir != "" {
		seeds = append(seeds, lastDir)
	}
	if a.hist != nil {
		for _, rec := range a.hist.List("") {
			if rec.Dir != "" {
				seeds = append(seeds, rec.Dir)
			}
		}
	}

	a.stMu.Lock()
	defer a.stMu.Unlock()
	if a.st.SeededFromHistory {
		return
	}
	a.st.SeedRecent(seeds, state.MaxRecentDirs)
	a.st.SeededFromHistory = true
	if a.statePath != "" {
		state.Save(a.statePath, a.st)
	}
}

func (a *App) recordDir(dir string) {
	a.stMu.Lock()
	defer a.stMu.Unlock()
	if !a.st.AddRecent(dir, state.MaxRecentDirs) {
		return
	}
	if a.statePath != "" {
		state.Save(a.statePath, a.st)
	}
}

func (a *App) CreatePane(dir string, mode string, cols, rows int) (pane.Info, error) {
	return a.CreatePaneWithTerminal(dir, mode, "", cols, rows)
}

// CreatePaneWithTerminal creates a new pane using the requested terminal mode ("powershell", "wsl", or "" for default).
func (a *App) CreatePaneWithTerminal(dir string, mode string, terminalMode string, cols, rows int) (pane.Info, error) {
	a.wait()
	dir = state.CleanDir(dir)
	if dir == "" {
		dir = a.lastDir()
	}
	if st, err := os.Stat(dir); dir == "" || err != nil || !st.IsDir() {
		dir = os.Getenv("USERPROFILE")
	}
	var kind terminal.Kind
	if strings.TrimSpace(terminalMode) != "" {
		kind = terminal.NormalizeKind(terminalMode)
		if kind == "" {
			return pane.Info{}, fmt.Errorf("%w：%s", terminal.ErrUnknownTerminal, terminalMode)
		}
	}
	info, err := a.mgr.CreateWithTerminal(dir, pane.Mode(mode), kind, cols, rows)
	if err == nil {
		a.recordDir(dir)
	}
	return info, err
}

// GetTerminalConfig returns the active default terminal mode and metadata for all registered backends.
func (a *App) GetTerminalConfig() TerminalConfig {
	a.wait()
	if a.backends == nil {
		return TerminalConfig{DefaultMode: string(terminal.KindWSL), Backends: []terminal.BackendInfo{}}
	}
	return TerminalConfig{
		DefaultMode: string(a.backends.DefaultKind()),
		Backends:    a.backends.List(),
	}
}

// SetDefaultTerminalMode updates and persists the default terminal mode for new panes.
func (a *App) SetDefaultTerminalMode(mode string) (TerminalConfig, error) {
	a.wait()
	kind := terminal.NormalizeKind(mode)
	if kind == "" {
		return TerminalConfig{}, fmt.Errorf("%w：%s", terminal.ErrUnknownTerminal, mode)
	}
	if a.backends == nil {
		return TerminalConfig{}, terminal.ErrUnknownTerminal
	}
	if err := a.backends.SetDefault(kind); err != nil {
		return TerminalConfig{}, err
	}
	a.stMu.Lock()
	next := a.st
	next.TerminalMode = string(kind)
	if a.statePath != "" {
		if err := state.Save(a.statePath, next); err != nil {
			a.stMu.Unlock()
			return TerminalConfig{}, err
		}
	}
	a.st = next
	a.stMu.Unlock()
	return a.GetTerminalConfig(), nil
}

func (a *App) RestoreFromHistory(key string, cols, rows int) (RestoreResult, error) {
	a.wait()
	info, focus, err := a.mgr.Restore(key, cols, rows)
	if err == nil && !focus {
		if info.Dir != "" {
			a.recordDir(info.Dir)
		}
		a.notifyAutoTitle()
	}
	return RestoreResult{Pane: info, FocusExisting: focus}, err
}

// ChangePaneDir switches an existing pane's working directory in-place (carrying over any agy conversation),
// updates recent dirs, clears cached file paths, and refreshes Git branch state.
func (a *App) ChangePaneDir(id, dir string, cols, rows int) (ChangeDirResult, error) {
	a.wait()
	cleaned, err := a.ValidateDir(dir)
	if err != nil {
		return ChangeDirResult{}, err
	}
	info, changed, err := a.mgr.ChangeDir(id, cleaned, cols, rows)
	if err != nil {
		return ChangeDirResult{}, err
	}
	if !changed {
		return ChangeDirResult{Pane: info, Changed: false}, nil
	}
	a.recordDir(cleaned)
	a.forgetPaths(id)
	a.resetGitForDirChange(id)
	a.RefreshGit(id)
	return ChangeDirResult{Pane: info, Changed: true}, nil
}

// ResumePane re-enters an agy pane's conversation in-place after agy exited (or unconditionally when force is true).
func (a *App) ResumePane(id string, cols, rows int, force bool) (ResumeResult, error) {
	a.wait()
	info, err := a.mgr.Resume(id, cols, rows, force)
	if errors.Is(err, pane.ErrAgyRunning) {
		return ResumeResult{AlreadyRunning: true}, nil
	}
	if err != nil {
		return ResumeResult{}, err
	}
	return ResumeResult{Pane: info}, nil
}

// GetUsage queries `agy usage --json` in the background without opening or interrupting any conversation.
func (a *App) GetUsage() (usage.Report, error) {
	return a.getUsage("")
}

// GetPaneUsage must never fall back to credentials from a different backend.
func (a *App) GetPaneUsage(id string) (usage.Report, error) {
	a.wait()
	p, ok := a.lookupPane(id)
	if !ok {
		return usage.Report{}, pane.ErrNoSuchPane
	}
	kind := terminal.NormalizeKind(p.Terminal)
	if kind == "" {
		kind = terminal.KindWSL
	}
	return a.getUsage(kind)
}

func (a *App) getUsage(kind terminal.Kind) (usage.Report, error) {
	a.wait()
	timeout := a.usageTimeout
	if timeout <= 0 {
		timeout = usageFetchTimeout
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	var raw []byte
	var err error
	if a.runUsageFn != nil {
		raw, err = a.runUsageFn(ctx)
	} else if kind == terminal.KindPowerShell {
		raw, err = runNativeAgyUsage(ctx, a.resolveNativeAgyExe())
	} else if kind == terminal.KindWSL {
		raw, err = runAgyUsage(ctx, a.cmdExe, a.realAgy)
	} else if kind != "" {
		return usage.Report{}, errors.New("当前终端暂不支持用量查询")
	} else {
		raw, err = a.runAgyUsageAuto(ctx)
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return usage.Report{}, errors.New("查询用量超时，请检查代理或网络后重试")
		}
		if len(raw) > 0 {
			if rep, parseErr := usage.ParseOutput(raw, a.now()); parseErr == nil && len(rep.Groups) > 0 {
				return rep, nil
			}
		}
		return usage.Report{}, fmt.Errorf("查询用量失败：%w", err)
	}
	return usage.ParseOutput(raw, a.now())
}

func (a *App) WritePane(id, data string) error {
	a.wait()
	return a.mgr.Write(id, []byte(data))
}

func (a *App) ResizePane(id string, cols, rows int) error {
	a.wait()
	return a.mgr.Resize(id, cols, rows)
}

// ClosePane returns pane.ErrNoSuchPane for unknown panes so the UI can drop them;
// otherwise the result arrives later as a pane:exit event (Close waits for the Ctrl+C grace period).
func (a *App) ClosePane(id string) error {
	a.wait()
	if !a.mgr.Has(id) {
		return pane.ErrNoSuchPane
	}
	go a.mgr.Close(id)
	return nil
}

func (a *App) RenamePane(id, name string) error {
	a.wait()
	if err := a.mgr.Rename(id, name); err != nil {
		return err
	}
	if strings.TrimSpace(name) != "" {
		a.forgetAutoTitle(id)
	}
	return nil
}

func (a *App) SetPaneColor(id, color string) error {
	a.wait()
	return a.mgr.SetColor(id, color)
}

func (a *App) SetPanePermissionPolicy(id, policy string, cols, rows int) (pane.PermissionPolicyResult, error) {
	a.wait()
	return a.mgr.SetPermissionPolicy(id, policy, cols, rows)
}

func (a *App) ListHistory(query string) []history.Record {
	a.wait()
	return a.hist.List(query)
}

func (a *App) DeleteHistory(key string) error {
	a.wait()
	return a.hist.Delete(key)
}

func (a *App) DeleteHistoryDir(dir string) (int, error) {
	a.wait()
	return a.hist.DeleteByDir(dir)
}

func (a *App) DeleteHistoryBatch(keys []string) (int, error) {
	a.wait()
	return a.hist.DeleteMany(keys)
}

func (a *App) PickDirectory() (string, error) {
	a.wait()
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择工作目录", DefaultDirectory: a.lastDir()})
}

func (a *App) ListRecentDirs() []string {
	a.wait()
	a.stMu.Lock()
	defer a.stMu.Unlock()
	if len(a.st.RecentDirs) == 0 {
		return []string{}
	}
	out := make([]string, len(a.st.RecentDirs))
	copy(out, a.st.RecentDirs)
	return out
}

func (a *App) RemoveRecentDir(dir string) error {
	a.wait()
	a.stMu.Lock()
	defer a.stMu.Unlock()
	if !a.st.RemoveRecent(dir) {
		return nil
	}
	if a.statePath == "" {
		return nil
	}
	return state.Save(a.statePath, a.st)
}

func (a *App) ListSnippets() []state.Snippet {
	a.wait()
	a.stMu.Lock()
	defer a.stMu.Unlock()
	if !a.st.SnippetsSeeded {
		a.st.Snippets = append([]state.Snippet(nil), state.DefaultSnippets...)
		a.st.SnippetsSeeded = true
		if a.statePath != "" {
			state.Save(a.statePath, a.st)
		}
	}
	out := make([]state.Snippet, len(a.st.Snippets))
	copy(out, a.st.Snippets)
	return out
}

func (a *App) SaveSnippets(list []state.Snippet) error {
	a.wait()
	filtered := make([]state.Snippet, 0, len(list))
	for _, item := range list {
		if strings.TrimSpace(item.Title) == "" && strings.TrimSpace(item.Text) == "" {
			continue
		}
		filtered = append(filtered, item)
	}
	a.stMu.Lock()
	defer a.stMu.Unlock()
	a.st.Snippets = filtered
	a.st.SnippetsSeeded = true
	if a.statePath == "" {
		return nil
	}
	return state.Save(a.statePath, a.st)
}

func cloneFileOpenConfig(cfg state.FileOpenConfig) state.FileOpenConfig {
	rules := make([]state.FileOpenRule, len(cfg.Rules))
	copy(rules, cfg.Rules)
	return state.FileOpenConfig{
		DefaultMode: cfg.DefaultMode,
		DirMode:     cfg.DirMode,
		Rules:       rules,
	}
}

func (a *App) currentFileOpenConfig() state.FileOpenConfig {
	a.stMu.Lock()
	defer a.stMu.Unlock()
	if !a.st.FileOpenSeeded {
		a.st.FileOpen = state.DefaultFileOpenConfig()
		a.st.FileOpenSeeded = true
		if a.statePath != "" {
			state.Save(a.statePath, a.st)
		}
	} else {
		a.st.FileOpen = state.SanitizeLoadedFileOpenConfig(a.st.FileOpen)
	}
	return cloneFileOpenConfig(a.st.FileOpen)
}

func (a *App) GetFileOpenConfig() state.FileOpenConfig {
	a.wait()
	return a.currentFileOpenConfig()
}

func (a *App) SaveFileOpenConfig(cfg state.FileOpenConfig) (state.FileOpenConfig, error) {
	a.wait()
	norm, err := state.NormalizeFileOpenConfig(cfg)
	if err != nil {
		return state.FileOpenConfig{}, err
	}
	a.stMu.Lock()
	defer a.stMu.Unlock()
	next := a.st
	next.FileOpen = cloneFileOpenConfig(norm)
	next.FileOpenSeeded = true
	if a.statePath != "" {
		if err := state.Save(a.statePath, next); err != nil {
			return state.FileOpenConfig{}, err
		}
	}
	a.st = next
	return cloneFileOpenConfig(norm), nil
}

func (a *App) ResetFileOpenConfig() (state.FileOpenConfig, error) {
	a.wait()
	def := state.DefaultFileOpenConfig()
	a.stMu.Lock()
	defer a.stMu.Unlock()
	next := a.st
	next.FileOpen = cloneFileOpenConfig(def)
	next.FileOpenSeeded = true
	if a.statePath != "" {
		if err := state.Save(a.statePath, next); err != nil {
			return state.FileOpenConfig{}, err
		}
	}
	a.st = next
	return cloneFileOpenConfig(def), nil
}

func (a *App) ValidateDir(dir string) (string, error) {
	cleaned := state.CleanDir(dir)
	if cleaned == "" {
		return "", errors.New("请输入目录路径")
	}
	st, err := os.Stat(cleaned)
	if errors.Is(err, os.ErrNotExist) {
		return "", errors.New("目录不存在")
	}
	if err != nil {
		return "", fmt.Errorf("访问目录失败：%w", err)
	}
	if !st.IsDir() {
		return "", errors.New("目标路径为文件，请输入文件夹路径")
	}
	return cleaned, nil
}

func (a *App) Palette() []string { return palette.Colors }

// windowClassName is the Win32 class of the main window; FlashTaskbar finds the window by it.
const windowClassName = "superTerWindow"

// FlashTaskbar flashes the taskbar button until the window comes to the foreground.
func (a *App) FlashTaskbar() error {
	a.wait()
	return flashTaskbar(windowClassName)
}

// RefreshGit reads the Git branch for pane id and emits pane:git if it changed
// (or on the first explicit refresh when a non-empty branch was cached before view mount).
func (a *App) RefreshGit(id string) {
	a.wait()
	if a.mgr == nil {
		return
	}
	for _, p := range a.mgr.List() {
		if p.ID == id {
			a.refreshPaneGit(p, true)
			return
		}
	}
	a.forgetGit(id)
}

// ListGitWorktrees returns the repository's main working tree and linked worktrees for paneID.
func (a *App) ListGitWorktrees(paneID string) (GitWorktreeList, error) {
	a.wait()
	p, ok := a.lookupPane(paneID)
	if !ok {
		return GitWorktreeList{}, pane.ErrNoSuchPane
	}

	a.gitMu.Lock()
	cached := a.gitCache[paneID]
	a.gitMu.Unlock()

	mode := normalizeGitMode(cached.mode)
	pinned := cached.pinnedGitDir
	tracker := cached.tracker

	timeout := a.effectiveGitTimeout()
	type listRes struct {
		startup  string
		items    []gitinfo.Worktree
		detected string
		err      error
	}
	ch := make(chan listRes, 1)
	go func() {
		st, items, err := a.listWorktrees(p.Dir)
		if err != nil {
			ch <- listRes{err: err}
			return
		}
		detected := tracker.DetectedGitDir
		if mode == "auto" && hasLinkedWorktrees(items) && p.Mode == string(pane.ModeAgy) && strings.TrimSpace(p.ConvID) != "" {
			mainRoot := mainWorktreePath(items)
			if d, _ := a.updateTranscript(&tracker, p.ConvID, a.transcriptPathFor(terminal.NormalizeKind(p.Terminal), p.ConvID), mainRoot, items); d != "" || tracker.DetectedGitDir == "" {
				detected = tracker.DetectedGitDir
			}
		}
		ch <- listRes{startup: st, items: items, detected: detected}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var res listRes
	select {
	case res = <-ch:
	case <-timer.C:
		return GitWorktreeList{}, errors.New("读取 worktree 列表超时")
	}
	if res.err != nil {
		return GitWorktreeList{}, res.err
	}

	activeGitDir, effectiveMode, _ := resolveActiveWorktree(res.startup, res.items, mode, pinned, res.detected)

	outItems := make([]GitWorktreeItem, 0, len(res.items))
	for _, wt := range res.items {
		outItems = append(outItems, GitWorktreeItem{
			Path:      wt.Path,
			GitDir:    wt.GitDir,
			Branch:    wt.Branch,
			IsMain:    wt.IsMain,
			IsStartup: gitinfo.SameGitDir(wt.GitDir, res.startup),
			Active:    gitinfo.SameGitDir(wt.GitDir, activeGitDir),
		})
	}
	return GitWorktreeList{
		Mode:          effectiveMode,
		ActiveGitDir:  activeGitDir,
		StartupGitDir: res.startup,
		CanAuto:       p.Mode == string(pane.ModeAgy),
		Items:         outItems,
	}, nil
}

// SelectGitWorktree pins paneID to gitDir (manual mode) or restores auto tracking when gitDir is empty.
func (a *App) SelectGitWorktree(paneID string, gitDir string) error {
	a.wait()
	p, ok := a.lookupPane(paneID)
	if !ok {
		return pane.ErrNoSuchPane
	}
	target := strings.TrimSpace(gitDir)
	if target == "" {
		a.gitMu.Lock()
		if a.gitCache == nil {
			a.gitCache = make(map[string]gitCacheEntry)
		}
		entry := a.gitCache[paneID]
		entry.gen++
		entry.dir = p.Dir
		entry.mode = "auto"
		entry.pinnedGitDir = ""
		a.gitCache[paneID] = entry
		a.gitMu.Unlock()
		a.refreshPaneGit(p, true)
		return nil
	}

	timeout := a.effectiveGitTimeout()
	type listRes struct {
		items []gitinfo.Worktree
		err   error
	}
	ch := make(chan listRes, 1)
	go func() {
		_, items, err := a.listWorktrees(p.Dir)
		ch <- listRes{items: items, err: err}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var res listRes
	select {
	case res = <-ch:
	case <-timer.C:
		return errors.New("校验 worktree 超时")
	}
	if res.err != nil {
		return res.err
	}

	var matched string
	for _, wt := range res.items {
		if gitinfo.SameGitDir(wt.GitDir, target) {
			matched = wt.GitDir
			break
		}
	}
	if matched == "" {
		return fmt.Errorf("无效的 worktree：%s", target)
	}

	a.gitMu.Lock()
	if a.gitCache == nil {
		a.gitCache = make(map[string]gitCacheEntry)
	}
	entry := a.gitCache[paneID]
	entry.gen++
	entry.dir = p.Dir
	entry.mode = "manual"
	entry.pinnedGitDir = matched
	a.gitCache[paneID] = entry
	a.gitMu.Unlock()

	a.refreshPaneGit(p, true)
	return nil
}

func (a *App) pollGit() {
	t := time.NewTicker(gitPollInterval)
	defer t.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-t.C:
		}
		a.pollGitOnce()
	}
}

func (a *App) pollGitOnce() {
	if a.mgr == nil {
		return
	}
	panes := a.mgr.List()
	live := make(map[string]struct{}, len(panes))
	for _, p := range panes {
		live[p.ID] = struct{}{}
	}
	a.gitMu.Lock()
	for id := range a.gitCache {
		if _, ok := live[id]; !ok {
			delete(a.gitCache, id)
		}
	}
	a.gitMu.Unlock()

	for _, p := range panes {
		if strings.HasPrefix(p.Dir, `\\`) {
			continue
		}
		a.refreshPaneGit(p, false)
	}
}

func (a *App) forgetGit(id string) {
	a.gitMu.Lock()
	delete(a.gitCache, id)
	a.gitMu.Unlock()
}

func (a *App) resetGitForDirChange(id string) {
	a.gitMu.Lock()
	if entry, ok := a.gitCache[id]; ok {
		entry.gen++
		entry.dir = ""
		entry.gitDir = ""
		entry.mode = "auto"
		entry.pinnedGitDir = ""
		entry.tracker = gitinfo.TranscriptState{}
		entry.refreshed = false
		a.gitCache[id] = entry
	}
	a.gitMu.Unlock()
}

type gitReadResult struct {
	startupGitDir  string
	activeGitDir   string
	mode           string
	pinnedGitDir   string
	tracker        gitinfo.TranscriptState
	branch         string
	worktree       string
	isWorktree     bool
	manual         bool
	hasWorktrees   bool
	transientError bool
}

func (a *App) refreshPaneGit(p pane.Info, explicit bool) {
	id, dir := p.ID, p.Dir

	a.gitMu.Lock()
	cached := a.gitCache[id]
	startGen := cached.gen
	cachedGitDir := ""
	if cached.dir == dir {
		cachedGitDir = cached.gitDir
	}
	mode := normalizeGitMode(cached.mode)
	pinnedGitDir := cached.pinnedGitDir
	tracker := cached.tracker
	a.gitMu.Unlock()

	readBranch := a.readBranchFn
	if readBranch == nil {
		readBranch = gitinfo.Branch
	}
	retryDelay := a.headRetryDelay
	if retryDelay <= 0 {
		retryDelay = defaultHeadRetryDelay
	}
	timeout := a.effectiveGitTimeout()

	ch := make(chan gitReadResult, 1)
	go func() {
		// Legacy / test-hook single-repo path when findGitDirFn is explicitly injected without listWorktreesFn.
		if a.findGitDirFn != nil && a.listWorktreesFn == nil {
			gd := cachedGitDir
			var branch string
			if gd != "" {
				b, transient, err := readBranchWithRetry(readBranch, gd, retryDelay)
				if err == nil {
					branch = b
				} else if transient {
					ch <- gitReadResult{transientError: true}
					return
				} else {
					gd = ""
				}
			}
			if gd == "" && dir != "" {
				if found, err := a.findGitDirFn(dir); err == nil {
					b, transient, err := readBranchWithRetry(readBranch, found, retryDelay)
					if err == nil {
						gd = found
						branch = b
					} else if transient {
						ch <- gitReadResult{transientError: true}
						return
					}
				}
			}
			ch <- gitReadResult{
				startupGitDir: gd,
				activeGitDir:  gd,
				mode:          "auto",
				tracker:       tracker,
				branch:        branch,
			}
			return
		}

		startupGitDir, items, err := a.listWorktrees(dir)
		if err != nil {
			// If startup gitDir vanished, clear branch; if directory still exists, check transient read.
			if cachedGitDir != "" {
				if st, stErr := os.Stat(cachedGitDir); stErr == nil && st.IsDir() {
					ch <- gitReadResult{transientError: true}
					return
				}
			}
			ch <- gitReadResult{
				mode:    "auto",
				tracker: tracker,
			}
			return
		}

		hasLinked := hasLinkedWorktrees(items)
		if mode == "auto" && hasLinked && p.Mode == string(pane.ModeAgy) && strings.TrimSpace(p.ConvID) != "" {
			mainRoot := mainWorktreePath(items)
			_, _ = a.updateTranscript(&tracker, p.ConvID, a.transcriptPathFor(terminal.NormalizeKind(p.Terminal), p.ConvID), mainRoot, items)
		}

		activeGitDir, effectiveMode, effectivePinned := resolveActiveWorktree(startupGitDir, items, mode, pinnedGitDir, tracker.DetectedGitDir)
		if effectiveMode == "auto" && tracker.DetectedGitDir != "" && !hasWorktreeGitDir(items, tracker.DetectedGitDir) {
			tracker.DetectedGitDir = ""
		}

		branch, transient, err := readBranchWithRetry(readBranch, activeGitDir, retryDelay)
		if err != nil {
			if transient {
				ch <- gitReadResult{transientError: true}
				return
			}
			// If active worktree disappeared between list and read, fall back to startup gitDir.
			if !gitinfo.SameGitDir(activeGitDir, startupGitDir) {
				activeGitDir = startupGitDir
				effectiveMode = "auto"
				effectivePinned = ""
				tracker.DetectedGitDir = ""
				b2, tr2, err2 := readBranchWithRetry(readBranch, startupGitDir, retryDelay)
				if err2 == nil {
					branch = b2
				} else if tr2 {
					ch <- gitReadResult{transientError: true}
					return
				}
			}
		}

		wtPath := worktreePathFor(items, activeGitDir)
		isWt := activeGitDir != "" && startupGitDir != "" && !gitinfo.SameGitDir(activeGitDir, startupGitDir)
		ch <- gitReadResult{
			startupGitDir: startupGitDir,
			activeGitDir:  activeGitDir,
			mode:          effectiveMode,
			pinnedGitDir:  effectivePinned,
			tracker:       tracker,
			branch:        branch,
			worktree:      wtPath,
			isWorktree:    isWt,
			manual:        effectiveMode == "manual",
			hasWorktrees:  hasLinked,
		}
	}()

	var res gitReadResult
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res = <-ch:
	case <-timer.C:
		return
	}

	if res.transientError {
		return
	}

	if a.mgr == nil || !a.mgr.Has(id) {
		a.forgetGit(id)
		return
	}

	a.gitMu.Lock()
	if a.gitCache == nil {
		a.gitCache = make(map[string]gitCacheEntry)
	}
	prev := a.gitCache[id]
	if prev.gen != startGen {
		a.gitMu.Unlock()
		return
	}
	changed := prev.branch != res.branch ||
		prev.worktree != res.worktree ||
		prev.isWorktree != res.isWorktree ||
		prev.manual != res.manual ||
		prev.hasWorktrees != res.hasWorktrees
	shouldEmit := changed || (explicit && !prev.refreshed && res.branch != "")
	a.gitCache[id] = gitCacheEntry{
		gen:          prev.gen + 1,
		dir:          dir,
		gitDir:       res.startupGitDir,
		mode:         res.mode,
		pinnedGitDir: res.pinnedGitDir,
		tracker:      res.tracker,
		branch:       res.branch,
		worktree:     res.worktree,
		isWorktree:   res.isWorktree,
		manual:       res.manual,
		hasWorktrees: res.hasWorktrees,
		refreshed:    prev.refreshed || explicit,
	}
	a.gitMu.Unlock()

	if shouldEmit {
		a.emit("pane:git", map[string]any{
			"id":           id,
			"branch":       res.branch,
			"worktree":     res.worktree,
			"isWorktree":   res.isWorktree,
			"manual":       res.manual,
			"hasWorktrees": res.hasWorktrees,
		})
	}
}

func (a *App) effectiveGitTimeout() time.Duration {
	if a.gitTimeout > 0 {
		return a.gitTimeout
	}
	return gitReadTimeout
}

func (a *App) listWorktrees(dir string) (string, []gitinfo.Worktree, error) {
	if a.listWorktreesFn != nil {
		return a.listWorktreesFn(dir)
	}
	return gitinfo.ListWorktrees(dir)
}

func (a *App) updateTranscript(st *gitinfo.TranscriptState, convID, transcriptPath, mainRoot string, worktrees []gitinfo.Worktree) (string, error) {
	if a.updateTranscriptFn != nil {
		return a.updateTranscriptFn(st, convID, transcriptPath, mainRoot, worktrees)
	}
	return gitinfo.UpdateTranscriptWorktree(st, convID, transcriptPath, mainRoot, worktrees)
}

func (a *App) transcriptPath(convID string) string {
	return a.transcriptPathFor("", convID)
}

func (a *App) transcriptPathFor(termKind terminal.Kind, convID string) string {
	root := a.brainRoot
	if root == "" && a.backends != nil && termKind != "" {
		if b, ok := a.backends.Get(termKind); ok {
			root = b.BrainRoot()
		}
	}
	if root == "" {
		root = defaultBrainRoot
	}
	if strings.HasPrefix(root, `\\`) {
		return paths.JoinWin(root, convID, ".system_generated", "logs", "transcript.jsonl")
	}
	return filepath.Join(root, convID, ".system_generated", "logs", "transcript.jsonl")
}

func (a *App) resolveNativeAgyExe() string {
	if a.psBackend != nil {
		if p := a.psBackend.AgyPath(); p != "" {
			return p
		}
	}
	return strings.TrimSpace(a.nativeAgy)
}

func (a *App) runAgyUsageAuto(ctx context.Context) ([]byte, error) {
	preferNative := a.backends != nil && a.backends.DefaultKind() == terminal.KindPowerShell
	nativeExe := a.resolveNativeAgyExe()
	hasWSL := strings.TrimSpace(a.realAgy) != "" && fileExists(a.realAgy)
	if preferNative {
		if nativeExe != "" {
			return runNativeAgyUsage(ctx, nativeExe)
		}
		if hasWSL {
			return runAgyUsage(ctx, a.cmdExe, a.realAgy)
		}
		return nil, errors.New(terminal.MissingAgyExeMessage(os.Getenv("LOCALAPPDATA")))
	}
	if hasWSL {
		return runAgyUsage(ctx, a.cmdExe, a.realAgy)
	}
	if nativeExe != "" {
		return runNativeAgyUsage(ctx, nativeExe)
	}
	return runAgyUsage(ctx, a.cmdExe, a.realAgy)
}

func (a *App) runAgyTitleFor(ctx context.Context, termKind terminal.Kind, prompt string) ([]byte, error) {
	nativeExe := a.resolveNativeAgyExe()
	hasWSL := strings.TrimSpace(a.realAgy) != "" && fileExists(a.realAgy)
	preferNative := termKind == terminal.KindPowerShell || (termKind == "" && a.backends != nil && a.backends.DefaultKind() == terminal.KindPowerShell)
	if preferNative {
		if nativeExe != "" {
			return runNativeAgyTitle(ctx, nativeExe, a.titleWorkDir, prompt)
		}
		if hasWSL {
			return runAgyTitle(ctx, a.cmdExe, a.realAgy, a.titleWorkDir, prompt)
		}
		return nil, errors.New("未找到原生 agy.exe")
	}
	if hasWSL {
		return runAgyTitle(ctx, a.cmdExe, a.realAgy, a.titleWorkDir, prompt)
	}
	if nativeExe != "" {
		return runNativeAgyTitle(ctx, nativeExe, a.titleWorkDir, prompt)
	}
	return runAgyTitle(ctx, a.cmdExe, a.realAgy, a.titleWorkDir, prompt)
}

func (a *App) lookupPane(paneID string) (pane.Info, bool) {
	if a.mgr == nil || paneID == "" {
		return pane.Info{}, false
	}
	for _, p := range a.mgr.List() {
		if p.ID == paneID {
			return p, true
		}
	}
	return pane.Info{}, false
}

func normalizeGitMode(mode string) string {
	if mode == "manual" {
		return "manual"
	}
	return "auto"
}

func hasLinkedWorktrees(items []gitinfo.Worktree) bool {
	for _, wt := range items {
		if !wt.IsMain {
			return true
		}
	}
	return false
}

func hasWorktreeGitDir(items []gitinfo.Worktree, gitDir string) bool {
	if strings.TrimSpace(gitDir) == "" {
		return false
	}
	for _, wt := range items {
		if gitinfo.SameGitDir(wt.GitDir, gitDir) {
			return true
		}
	}
	return false
}

func mainWorktreePath(items []gitinfo.Worktree) string {
	for _, wt := range items {
		if wt.IsMain {
			return wt.Path
		}
	}
	return ""
}

func worktreePathFor(items []gitinfo.Worktree, gitDir string) string {
	for _, wt := range items {
		if gitinfo.SameGitDir(wt.GitDir, gitDir) {
			return wt.Path
		}
	}
	return ""
}

func resolveActiveWorktree(startupGitDir string, items []gitinfo.Worktree, mode, pinnedGitDir, detectedGitDir string) (activeGitDir, effectiveMode, effectivePinned string) {
	if mode == "manual" {
		if hasWorktreeGitDir(items, pinnedGitDir) {
			return pinnedGitDir, "manual", pinnedGitDir
		}
		// Pinned worktree disappeared: drop manual lock and fall back.
		mode = "auto"
		pinnedGitDir = ""
	}
	if detectedGitDir != "" && hasWorktreeGitDir(items, detectedGitDir) {
		return detectedGitDir, "auto", ""
	}
	return startupGitDir, "auto", ""
}

func readBranchWithRetry(readBranch func(string) (string, error), gitDir string, retryDelay time.Duration) (branch string, transient bool, err error) {
	if strings.TrimSpace(gitDir) == "" {
		return "", false, gitinfo.ErrNotRepo
	}
	b, err := readBranch(gitDir)
	if err == nil {
		return b, false, nil
	}
	st, statErr := os.Stat(gitDir)
	if statErr != nil || !st.IsDir() {
		return "", false, err
	}
	if retryDelay > 0 {
		time.Sleep(retryDelay)
	}
	b, err = readBranch(gitDir)
	if err == nil {
		return b, false, nil
	}
	st, statErr = os.Stat(gitDir)
	if statErr == nil && st.IsDir() {
		return "", true, err
	}
	return "", false, err
}

// ResolvePaths checks whether each candidate path exists for paneID, returning
// a slice of equal length containing the Windows absolute path or "" when absent.
func (a *App) ResolvePaths(paneID string, candidates []string) []string {
	a.wait()
	out := make([]string, len(candidates))
	if len(candidates) == 0 {
		return out
	}
	baseDir, ok := a.lookupPaneDir(paneID)
	if !ok {
		a.forgetPaths(paneID)
		return out
	}

	allowWSL := a.paneUsesWSLPaths(paneID)
	for i, cand := range candidates {
		winPath, ok := filelink.ToWindowsForTerminal(baseDir, cand, allowWSL)
		if !ok {
			continue
		}
		key := pathCacheKey{paneID: paneID, winPath: winPath}
		now := a.now()

		a.pathMu.Lock()
		entry, cached := a.pathCache[key]
		a.pathMu.Unlock()
		if cached && now.Before(entry.expiresAt) {
			if entry.exists {
				out[i] = winPath
			}
			continue
		}

		exists := a.statExistsWithTimeout(winPath)
		if _, alive := a.lookupPaneDir(paneID); alive {
			exp := a.now()
			a.pathMu.Lock()
			if a.pathCache == nil {
				a.pathCache = make(map[pathCacheKey]pathCacheEntry)
			} else if len(a.pathCache) > 512 {
				for k, v := range a.pathCache {
					if !exp.Before(v.expiresAt) {
						delete(a.pathCache, k)
					}
				}
			}
			a.pathCache[key] = pathCacheEntry{
				exists:    exists,
				expiresAt: exp.Add(pathCacheTTL),
			}
			a.pathMu.Unlock()
		}
		if exists {
			out[i] = winPath
		}
	}
	return out
}

var errNoAssociation = errors.New("no file association")

type openPathError struct {
	msg   string
	cause error
}

func (e *openPathError) Error() string { return e.msg }
func (e *openPathError) Unwrap() error { return e.cause }

// OpenInEditor opens winPath using either VS Code or the Windows default application
// according to the persisted FileOpenConfig, directory detection, and safety guardrails.
func (a *App) OpenInEditor(winPath string, line, col int) error {
	a.wait()
	if strings.TrimSpace(winPath) == "" {
		return errors.New("empty path")
	}
	cfg := a.currentFileOpenConfig()
	isDir := a.statIsDirWithTimeout(winPath)
	decision := filelink.ResolveOpenDecision(winPath, isDir, line, col, cfg)
	if decision.Action == filelink.OpenActionBlocked {
		return &openPathError{
			msg:   fmt.Sprintf("为防止误运行，已拦截用系统默认程序打开：%s", winPath),
			cause: filelink.ErrBlockedExecutable,
		}
	}
	open := a.openURLFn
	if open == nil {
		open = openURL
	}
	if err := open(decision.Target); err != nil {
		if decision.Action == filelink.OpenActionSystem {
			if errors.Is(err, errNoAssociation) {
				return &openPathError{
					msg:   fmt.Sprintf("无法用系统默认程序打开（未关联默认应用）：%s", winPath),
					cause: err,
				}
			}
			return &openPathError{
				msg:   fmt.Sprintf("无法用系统默认程序打开：%s", winPath),
				cause: err,
			}
		}
		return &openPathError{
			msg:   fmt.Sprintf("无法用 VS Code 打开：%s", winPath),
			cause: err,
		}
	}
	return nil
}

// OpenExternalURL validates that rawURL is an http or https URL with a non-empty host
// and opens it in the user's default browser via Win32 ShellExecuteW (zero PowerShell).
func (a *App) OpenExternalURL(rawURL string) error {
	a.wait()
	cleaned := strings.TrimSpace(rawURL)
	if cleaned == "" {
		return errors.New("空的链接地址")
	}
	for i := 0; i < len(cleaned); i++ {
		if cleaned[i] < 0x20 || cleaned[i] == 0x7f {
			return errors.New("链接包含非法控制字符")
		}
	}
	u, err := url.Parse(cleaned)
	if err != nil || u.Host == "" || (!strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https")) {
		return fmt.Errorf("不支持的外部链接：%s", cleaned)
	}
	open := a.openURLFn
	if open == nil {
		open = openURL
	}
	if err := open(cleaned); err != nil {
		return &openPathError{
			msg:   fmt.Sprintf("无法在浏览器打开：%s", cleaned),
			cause: err,
		}
	}
	return nil
}

// SaveClipboardImage validates and atomically writes a base64-encoded clipboard image
// into %LOCALAPPDATA%\superTer\clipboard and returns both Windows and WSL paths.
func (a *App) SaveClipboardImage(mimeType, dataBase64 string) (clipimg.SavedImage, error) {
	a.wait()
	dir := a.clipDir
	if dir == "" {
		dir = filepath.Join(paths.DataDir(), "clipboard")
	}
	toWSL := a.clipToWSLFn
	if toWSL == nil {
		toWSL = func(p string) (string, error) {
			wsl, err := paths.WinToWSL(p)
			if err != nil {
				if a.backends != nil && a.backends.DefaultKind() != terminal.KindWSL {
					return "", nil
				}
				return "", err
			}
			return wsl, nil
		}
	}
	return clipimg.Save(dir, mimeType, dataBase64, a.now, toWSL)
}

func (a *App) paneUsesWSLPaths(paneID string) bool {
	if p, ok := a.lookupPane(paneID); ok {
		kind := terminal.NormalizeKind(p.Terminal)
		if kind != "" && a.backends != nil {
			if b, found := a.backends.Get(kind); found {
				return b.UsesWSLPaths()
			}
		}
		if kind == terminal.KindPowerShell || kind == terminal.KindMacOS {
			return false
		}
	}
	return true
}

func (a *App) now() time.Time {
	if a.nowFn != nil {
		return a.nowFn()
	}
	return time.Now()
}

func (a *App) lookupPaneDir(paneID string) (string, bool) {
	if a.paneDirFn != nil {
		return a.paneDirFn(paneID)
	}
	if a.mgr == nil || paneID == "" {
		return "", false
	}
	for _, p := range a.mgr.List() {
		if p.ID == paneID {
			return p.Dir, true
		}
	}
	return "", false
}

func (a *App) statExistsWithTimeout(winPath string) bool {
	stat := a.statFn
	if stat == nil {
		stat = statWinPath
	}
	timeout := a.statTimeout
	if timeout <= 0 {
		timeout = pathStatTimeout
	}
	ch := make(chan bool, 1)
	go func() {
		_, err := stat(winPath)
		ch <- (err == nil)
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case ok := <-ch:
		return ok
	case <-timer.C:
		return false
	}
}

func (a *App) statIsDirWithTimeout(winPath string) bool {
	stat := a.statFn
	if stat == nil {
		stat = statWinPath
	}
	timeout := a.statTimeout
	if timeout <= 0 {
		timeout = pathStatTimeout
	}
	ch := make(chan bool, 1)
	go func() {
		fi, err := stat(winPath)
		ch <- (err == nil && fi != nil && fi.IsDir())
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case isDir := <-ch:
		return isDir
	case <-timer.C:
		return false
	}
}

func (a *App) forgetPaths(id string) {
	a.pathMu.Lock()
	for k := range a.pathCache {
		if k.paneID == id {
			delete(a.pathCache, k)
		}
	}
	a.pathMu.Unlock()
}
