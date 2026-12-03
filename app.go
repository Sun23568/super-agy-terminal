package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"superter/internal/clipimg"
	"superter/internal/filelink"
	"superter/internal/gitinfo"
	"superter/internal/history"
	"superter/internal/palette"
	"superter/internal/pane"
	"superter/internal/paths"
	"superter/internal/psguard"
	"superter/internal/shim"
	"superter/internal/state"
)

const wslDistro = "AgentDeck"
const historyJSONL = `\\wsl.localhost\AgentDeck\home\agentdeck\.gemini\antigravity-cli\history.jsonl`

const (
	gitPollInterval = 5 * time.Second
	gitReadTimeout  = 500 * time.Millisecond
	pathCacheTTL    = 30 * time.Second
	pathStatTimeout = 300 * time.Millisecond
)

type gitCacheEntry struct {
	dir       string
	gitDir    string
	branch    string
	refreshed bool // true once an explicit RefreshGit has completed for this pane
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
	ctx       context.Context
	mgr       *pane.Manager
	hist      *history.Store
	statePath string
	stMu      sync.Mutex
	st        state.State
	startErr  error
	ready     chan struct{} // closed when startup finished; bindings wait on it

	emitFn       func(event string, payload any)
	findGitDirFn func(dir string) (string, error)
	readBranchFn func(gitDir string) (string, error)
	gitTimeout   time.Duration
	gitMu        sync.Mutex
	gitCache     map[string]gitCacheEntry

	paneDirFn   func(paneID string) (string, bool)
	statFn      func(winPath string) (os.FileInfo, error)
	nowFn       func() time.Time
	openURLFn   func(u string) error
	statTimeout time.Duration
	pathMu      sync.Mutex
	pathCache   map[pathCacheKey]pathCacheEntry

	clipDir     string
	clipToWSLFn func(string) (string, error)
}

type RestoreResult struct {
	Pane          pane.Info `json:"pane"`
	FocusExisting bool      `json:"focusExisting"`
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
	e.a.emit("pane:exit", map[string]string{"id": id})
}
func (e emitter) Conv(id, convID string) {
	e.a.emit("pane:conv", map[string]string{"id": id, "convId": convID})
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
	os.MkdirAll(panesDir, 0o755)
	go func(dir string) {
		_ = clipimg.Cleanup(dir, a.now(), clipimg.DefaultMaxAge, clipimg.DefaultMaxFiles)
	}(a.clipDir)
	a.statePath = filepath.Join(dataDir, "state.json")
	a.st = state.Load(a.statePath)

	var corrupt error
	h, err := history.Open(filepath.Join(dataDir, "history.json"))
	if errors.Is(err, history.ErrCorrupt) {
		corrupt = err
	} else if err != nil {
		a.startErr = err
	}
	a.hist = h
	a.seedRecentDirs()

	dataWSL, err := paths.WinToWSL(dataDir)
	if err != nil {
		a.startErr = fmt.Errorf("数据目录无法换算为 WSL 路径: %w", err)
	}
	logDirWSL := dataWSL + "/panes"
	fallback := filepath.Join(os.Getenv("LOCALAPPDATA"), `agy\launch\agy.cmd`)
	realAgy := shim.LocateAgy(os.Getenv("PATH"), shimDir, fallback, fileExists)
	if _, err := shim.Install(shimDir, realAgy, logDirWSL); err != nil {
		a.startErr = fmt.Errorf("写入 agy 垫片失败: %w", err)
	}

	sysRoot := os.Getenv("SystemRoot")
	if sysRoot == "" {
		sysRoot = `C:\Windows`
	}
	a.mgr = pane.New(pane.Deps{
		Start:        ptyStart,
		History:      h,
		Events:       emitter{a},
		Now:          time.Now,
		KillInWSL:    func(p string) error { return killInWSL(sysRoot, wslDistro, p) },
		CmdExe:       filepath.Join(sysRoot, "System32", "cmd.exe"),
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
		if a.startErr != nil {
			a.alert("", a.startErr.Error())
		}
	}()
	go a.guard()
	go a.pollGit()
}

func (a *App) guard() {
	reported := map[uint32]bool{}
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-t.C:
		}
		pids := a.mgr.PIDs()
		if len(pids) == 0 {
			continue
		}
		procs, err := psguard.Snapshot()
		if err != nil {
			continue
		}
		roots := make([]uint32, 0, len(pids))
		for pid := range pids {
			roots = append(roots, pid)
		}
		for root, bad := range psguard.FindForbidden(procs, roots) {
			for _, p := range bad {
				if reported[p.PID] {
					continue
				}
				reported[p.PID] = true
				a.alert(pids[root], fmt.Sprintf("检测到 PowerShell 进程被启动：%s (PID %d)", p.Exe, p.PID))
			}
		}
	}
}

func (a *App) beforeClose(ctx context.Context) bool {
	a.wait()
	if a.mgr != nil {
		a.mgr.CloseAll()
	}
	return false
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
	a.wait()
	dir = state.CleanDir(dir)
	if dir == "" {
		dir = a.lastDir()
	}
	if st, err := os.Stat(dir); dir == "" || err != nil || !st.IsDir() {
		dir = os.Getenv("USERPROFILE")
	}
	info, err := a.mgr.Create(dir, pane.Mode(mode), cols, rows)
	if err == nil {
		a.recordDir(dir)
	}
	return info, err
}

func (a *App) RestoreFromHistory(key string, cols, rows int) (RestoreResult, error) {
	a.wait()
	info, focus, err := a.mgr.Restore(key, cols, rows)
	if err == nil && !focus && info.Dir != "" {
		a.recordDir(info.Dir)
	}
	return RestoreResult{Pane: info, FocusExisting: focus}, err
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
	return a.mgr.Rename(id, name)
}

func (a *App) SetPaneColor(id, color string) error {
	a.wait()
	return a.mgr.SetColor(id, color)
}

func (a *App) ListHistory(query string) []history.Record {
	a.wait()
	return a.hist.List(query)
}

func (a *App) DeleteHistory(key string) error {
	a.wait()
	return a.hist.Delete(key)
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
			a.refreshPaneGit(p.ID, p.Dir, true)
			return
		}
	}
	a.forgetGit(id)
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
		a.refreshPaneGit(p.ID, p.Dir, false)
	}
}

func (a *App) forgetGit(id string) {
	a.gitMu.Lock()
	delete(a.gitCache, id)
	a.gitMu.Unlock()
}

type gitReadResult struct {
	gitDir string
	branch string
}

func (a *App) refreshPaneGit(id, dir string, explicit bool) {
	a.gitMu.Lock()
	cached := a.gitCache[id]
	cachedGitDir := ""
	if cached.dir == dir {
		cachedGitDir = cached.gitDir
	}
	a.gitMu.Unlock()

	findGitDir := a.findGitDirFn
	if findGitDir == nil {
		findGitDir = gitinfo.FindGitDir
	}
	readBranch := a.readBranchFn
	if readBranch == nil {
		readBranch = gitinfo.Branch
	}
	timeout := a.gitTimeout
	if timeout <= 0 {
		timeout = gitReadTimeout
	}

	ch := make(chan gitReadResult, 1)
	go func() {
		gd := cachedGitDir
		var branch string
		if gd != "" {
			if b, err := readBranch(gd); err == nil {
				branch = b
			} else {
				gd = ""
			}
		}
		if gd == "" && dir != "" {
			if found, err := findGitDir(dir); err == nil {
				if b, err := readBranch(found); err == nil {
					gd = found
					branch = b
				}
			}
		}
		ch <- gitReadResult{gitDir: gd, branch: branch}
	}()

	var res gitReadResult
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res = <-ch:
	case <-timer.C:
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
	shouldEmit := prev.branch != res.branch || (explicit && !prev.refreshed && res.branch != "")
	a.gitCache[id] = gitCacheEntry{
		dir:       dir,
		gitDir:    res.gitDir,
		branch:    res.branch,
		refreshed: prev.refreshed || explicit,
	}
	a.gitMu.Unlock()

	if shouldEmit {
		a.emit("pane:git", map[string]string{"id": id, "branch": res.branch})
	}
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

	for i, cand := range candidates {
		winPath, ok := filelink.ToWindows(baseDir, cand)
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
		toWSL = paths.WinToWSL
	}
	return clipimg.Save(dir, mimeType, dataBase64, a.now, toWSL)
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
