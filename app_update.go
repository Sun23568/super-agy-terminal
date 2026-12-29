package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"superter/internal/state"
	"superter/internal/updater"
	"superter/internal/version"
)

const (
	startupUpdateCheckDelay     = 4 * time.Second
	periodicUpdateCheckInterval = 5 * time.Minute
)

// UpdateStatus is returned to the frontend when checking or staging an update.
type UpdateStatus struct {
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	Available      bool   `json:"available"`
	Skipped        bool   `json:"skipped"`
	Staged         bool   `json:"staged"`
	Notes          string `json:"notes"`
	ReleaseURL     string `json:"releaseUrl"`
	ReadOnlyDir    bool   `json:"readOnlyDir,omitempty"`
}

func (a *App) onSecondInstance() {
	ctx := a.ctx
	if ctx == nil {
		return
	}
	runtime.WindowUnminimise(ctx)
	runtime.WindowShow(ctx)
	_ = flashTaskbar(windowClassName)
}

// UpdateMeta exposes build provenance, key readiness, and persisted update settings.
type UpdateMeta struct {
	Version        string   `json:"version"`
	Commit         string   `json:"commit"`
	BuildTime      string   `json:"buildTime"`
	KeyConfigured  bool     `json:"keyConfigured"`
	KeyIDs         []string `json:"keyIds"`
	Proxy          string   `json:"proxy"`
	SkippedVersion string   `json:"skippedVersion"`
	ReleasesURL    string   `json:"releasesUrl"`
}

// GetUpdateMeta returns non-secret metadata for the Update Center modal.
func (a *App) GetUpdateMeta() UpdateMeta {
	a.wait()
	a.stMu.Lock()
	proxy := a.st.UpdateProxy
	skipped := a.st.SkippedVersion
	a.stMu.Unlock()

	var keyIDs []string
	if keys, err := updater.LoadTrustedKeys(); err == nil {
		keyIDs = make([]string, 0, len(keys))
		for id := range keys {
			keyIDs = append(keyIDs, id)
		}
		sort.Strings(keyIDs)
	}
	return UpdateMeta{
		Version:        version.Current(),
		Commit:         strings.TrimSpace(version.Commit),
		BuildTime:      strings.TrimSpace(version.BuildTime),
		KeyConfigured:  len(keyIDs) > 0,
		KeyIDs:         keyIDs,
		Proxy:          proxy,
		SkippedVersion: skipped,
		ReleasesURL:    updater.DefaultReleasesURL,
	}
}

// AppVersion returns the build version embedded via -ldflags.
func (a *App) AppVersion() string {
	return version.Current()
}

func (a *App) currentUpdaterClient() *updater.Client {
	a.updateMu.Lock()
	c := a.updateClient
	a.updateMu.Unlock()
	if c != nil {
		return c
	}
	a.stMu.Lock()
	proxy := a.st.UpdateProxy
	skipped := a.st.SkippedVersion
	a.stMu.Unlock()
	return updater.NewClient(updater.Config{
		CurrentVersion: version.Current(),
		ProxyURL:       proxy,
		SkippedVersion: skipped,
	})
}

func (a *App) consumeUpdateErrLog() string {
	fn := a.selfExeFn
	if fn == nil {
		fn = os.Executable
	}
	exe, err := fn()
	if err != nil {
		return ""
	}
	return updater.ConsumeErrorLog(exe)
}

func (a *App) startBackgroundUpdateCheck() {
	delay := a.updateCheckDelay
	if delay <= 0 {
		delay = startupUpdateCheckDelay
	}
	interval := a.updateCheckInterval
	if interval <= 0 {
		interval = periodicUpdateCheckInterval
	}
	go func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-a.ctx.Done():
			return
		}
		a.runBackgroundUpdateCheck()

		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				a.runBackgroundUpdateCheck()
			case <-a.ctx.Done():
				return
			}
		}
	}()
}

func (a *App) runBackgroundUpdateCheck() {
	a.updateMu.Lock()
	downloading := a.updateDownloading
	a.updateMu.Unlock()
	if downloading {
		return
	}
	st, err := a.CheckUpdate(false)
	if err != nil || !st.Available || st.Skipped {
		return
	}
	a.updateMu.Lock()
	shouldEmit := a.updateLastNotified != st.LatestVersion
	if shouldEmit {
		a.updateLastNotified = st.LatestVersion
	}
	a.updateMu.Unlock()
	if shouldEmit {
		a.emit("update:available", st)
	}
}

// CheckUpdate checks the signed remote release manifest and caches the result.
// When manual is false, errors are returned to callers so startup/periodic checks ignore them silently.
func (a *App) CheckUpdate(manual bool) (UpdateStatus, error) {
	a.wait()
	baseCtx := a.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, 20*time.Second)
	defer cancel()

	client := a.currentUpdaterClient()
	res, err := client.Check(ctx)
	if err != nil {
		return UpdateStatus{
			CurrentVersion: version.Current(),
			ReleaseURL:     updater.DefaultReleasesURL,
		}, err
	}
	a.updateMu.Lock()
	if a.updateDownloading && !manual {
		prev := a.updateCheck
		staged := a.updateStaged != ""
		a.updateMu.Unlock()
		if prev != nil {
			return UpdateStatus{
				CurrentVersion: prev.CurrentVersion,
				LatestVersion:  prev.LatestVersion,
				Available:      prev.Available,
				Skipped:        prev.Skipped,
				Staged:         staged,
				Notes:          prev.Notes,
				ReleaseURL:     prev.ReleaseURL,
			}, nil
		}
		return UpdateStatus{CurrentVersion: res.CurrentVersion, ReleaseURL: res.ReleaseURL}, nil
	}
	prev := a.updateCheck
	if !a.updateDownloading && (prev == nil || prev.LatestVersion != res.LatestVersion) {
		a.updateStaged = ""
	}
	cp := res
	a.updateCheck = &cp
	staged := a.updateStaged != ""
	a.updateMu.Unlock()

	if manual {
		res.Skipped = false
	}
	return UpdateStatus{
		CurrentVersion: res.CurrentVersion,
		LatestVersion:  res.LatestVersion,
		Available:      res.Available,
		Skipped:        res.Skipped,
		Staged:         staged,
		Notes:          res.Notes,
		ReleaseURL:     res.ReleaseURL,
	}, nil
}

// DownloadUpdate downloads and verifies the cached release into <exe>.new in the same directory.
func (a *App) DownloadUpdate() (UpdateStatus, error) {
	a.wait()
	a.updateMu.Lock()
	if a.updateDownloading {
		a.updateMu.Unlock()
		return UpdateStatus{CurrentVersion: version.Current(), ReleaseURL: updater.DefaultReleasesURL}, errors.New("正在下载更新，请稍候")
	}
	chk := a.updateCheck
	if chk == nil || !chk.Available {
		a.updateMu.Unlock()
		return UpdateStatus{CurrentVersion: version.Current(), ReleaseURL: updater.DefaultReleasesURL}, errors.New("当前没有可下载的新版本，请先检查更新")
	}
	a.updateDownloading = true
	a.updateMu.Unlock()
	defer func() {
		a.updateMu.Lock()
		a.updateDownloading = false
		a.updateMu.Unlock()
	}()

	selfFn := a.selfExeFn
	if selfFn == nil {
		selfFn = os.Executable
	}
	exe, err := selfFn()
	if err != nil {
		return UpdateStatus{}, fmt.Errorf("无法定位当前程序路径: %w", err)
	}

	baseCtx := a.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	client := a.currentUpdaterClient()
	stagedPath, err := client.Download(baseCtx, chk.Manifest, exe, func(p updater.Progress) {
		a.emit("update:progress", p)
	})
	if err != nil {
		return UpdateStatus{
			CurrentVersion: chk.CurrentVersion,
			LatestVersion:  chk.LatestVersion,
			Available:      chk.Available,
			Notes:          chk.Notes,
			ReleaseURL:     chk.ReleaseURL,
			ReadOnlyDir:    errors.Is(err, updater.ErrReadOnlyDir),
		}, err
	}

	a.updateMu.Lock()
	a.updateStaged = stagedPath
	a.updateMu.Unlock()

	return UpdateStatus{
		CurrentVersion: chk.CurrentVersion,
		LatestVersion:  chk.LatestVersion,
		Available:      chk.Available,
		Staged:         true,
		Notes:          chk.Notes,
		ReleaseURL:     chk.ReleaseURL,
	}, nil
}

// ApplyUpdate re-verifies the staged executable, spawns the detached same-directory helper,
// and requests a graceful Wails quit so beforeClose shuts down active panes cleanly.
func (a *App) ApplyUpdate() error {
	a.wait()
	a.updateMu.Lock()
	chk := a.updateCheck
	staged := a.updateStaged
	a.updateMu.Unlock()
	if chk == nil || staged == "" {
		return errors.New("尚未下载完成更新包")
	}
	if err := updater.VerifyStaged(staged, chk.Manifest); err != nil {
		return err
	}
	selfFn := a.selfExeFn
	if selfFn == nil {
		selfFn = os.Executable
	}
	exe, err := selfFn()
	if err != nil {
		return fmt.Errorf("无法定位当前程序路径: %w", err)
	}

	prep := a.prepareHlpFn
	if prep == nil {
		prep = updater.PrepareHelper
	}
	helperPath, err := prep(exe, exe)
	if err != nil {
		return err
	}

	launch := a.launchHlpFn
	if launch == nil {
		launch = updater.LaunchHelper
	}
	if err := launch(helperPath, exe, staged, os.Getpid()); err != nil {
		_ = os.Remove(helperPath)
		return fmt.Errorf("启动更新切换器失败: %w", err)
	}

	// The frontend already saved the workspace and confirmed interruption before applying.
	a.closeMu.Lock()
	a.closeApproved = true
	a.closeMu.Unlock()
	if a.quitFn != nil {
		a.quitFn()
	} else if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
	return nil
}

// SkipUpdateVersion persists a skipped version string so startup checks remain quiet for it.
func (a *App) SkipUpdateVersion(ver string) error {
	a.wait()
	norm := strings.TrimSpace(ver)
	if norm != "" {
		v, ok := version.Normalize(norm)
		if !ok {
			return fmt.Errorf("无效的版本号: %q", ver)
		}
		norm = v
	}
	a.stMu.Lock()
	a.st.SkippedVersion = norm
	snapshot := a.st
	p := a.statePath
	a.stMu.Unlock()
	if p != "" {
		return state.Save(p, snapshot)
	}
	return nil
}

// GetUpdateProxy returns the configured optional HTTP/HTTPS proxy URL for update checks.
func (a *App) GetUpdateProxy() string {
	a.wait()
	a.stMu.Lock()
	defer a.stMu.Unlock()
	return a.st.UpdateProxy
}

// SetUpdateProxy validates and persists an optional proxy URL for update checks (empty clears it).
func (a *App) SetUpdateProxy(raw string) error {
	a.wait()
	cleaned := strings.TrimSpace(raw)
	if cleaned != "" {
		u, err := url.Parse(cleaned)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5") {
			return fmt.Errorf("无效的代理地址: %q", raw)
		}
	}
	a.stMu.Lock()
	a.st.UpdateProxy = cleaned
	snapshot := a.st
	p := a.statePath
	a.stMu.Unlock()
	if p != "" {
		return state.Save(p, snapshot)
	}
	return nil
}
