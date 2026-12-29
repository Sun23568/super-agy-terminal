package terminal

import (
	"fmt"
	"path/filepath"
	"strings"

	"superter/internal/paths"
	"superter/internal/shim"
)

// WSLConfig configures the existing Windows cmd.exe + WSL (AgentDeck) terminal backend.
type WSLConfig struct {
	CmdExe       string
	ShimDir      string
	LogDirWSL    string
	HistoryJSONL string
	BrainRoot    string
	RealAgyCmd   string
	InitErr      error
	Exists       func(string) bool
	KillInWSL    func(logPathWSL string) error
}

// WSLBackend preserves the existing cmd.exe + agy.cmd shim + WSL AgentDeck mode.
type WSLBackend struct {
	cfg WSLConfig
}

// NewWSL creates a WSL terminal backend matching superTer's original cmd/WSL workflow.
func NewWSL(cfg WSLConfig) *WSLBackend {
	if cfg.Exists == nil {
		cfg.Exists = regularFileExists
	}
	return &WSLBackend{cfg: cfg}
}

func (b *WSLBackend) Kind() Kind { return KindWSL }

func (b *WSLBackend) Info() BackendInfo {
	cmdOK := strings.TrimSpace(b.cfg.CmdExe) != "" && b.cfg.Exists(b.cfg.CmdExe)
	agyOK := cmdOK && b.cfg.InitErr == nil && strings.TrimSpace(b.cfg.RealAgyCmd) != "" && b.cfg.Exists(b.cfg.RealAgyCmd)
	info := BackendInfo{
		Kind:       KindWSL,
		Label:      "WSL (AgentDeck)",
		Badge:      "WSL",
		PlainLabel: "cmd",
		Supported:  true,
		Available:  cmdOK,
		AgyReady:   agyOK,
		ShellPath:  b.cfg.CmdExe,
		AgyPath:    b.cfg.RealAgyCmd,
	}
	if b.cfg.InitErr != nil {
		info.AgyError = b.cfg.InitErr.Error()
	} else if !agyOK {
		info.AgyError = "未检测到 WSL 版 agy.cmd（需要配置 AgentDeck 发行版与 agy.cmd）"
	}
	return info
}

func (b *WSLBackend) BuildLaunch(req LaunchRequest) (LaunchSpec, error) {
	if req.Mode != LaunchPlain && b.cfg.InitErr != nil {
		return LaunchSpec{}, fmt.Errorf("WSL 模式初始化失败：%w", b.cfg.InitErr)
	}
	cmd := b.cfg.CmdExe
	switch req.Mode {
	case LaunchAgy:
		cmd += " /k agy"
	case LaunchResume:
		cmd += " /k agy -r " + req.ConvID
	}
	return LaunchSpec{
		CmdLine: cmd,
		Dir:     req.Dir,
		Env:     buildWSLEnv(req.BaseEnv, b.cfg.ShimDir, req.DataDir, req.PaneID),
	}, nil
}

func buildWSLEnv(baseEnv []string, shimDir, dataDir, paneID string) []string {
	out := make([]string, 0, len(baseEnv)+3)
	seenPath := false
	for _, kv := range baseEnv {
		i := strings.IndexByte(kv, '=')
		if i > 0 && strings.EqualFold(kv[:i], "PATH") {
			kv = kv[:i+1] + shimDir + ";" + kv[i+1:]
			seenPath = true
		}
		if i > 0 && (strings.EqualFold(kv[:i], envPaneID) || strings.EqualFold(kv[:i], envStateFile)) {
			continue
		}
		out = append(out, kv)
	}
	if !seenPath {
		out = append(out, "PATH="+shimDir)
	}
	return append(out, envPaneID+"="+paneID, envStateFile+"="+shim.StatePathWin(dataDir, paneID))
}

func (b *WSLBackend) LogPathLocal(dataDir, paneID string) string {
	return filepath.Join(dataDir, "panes", paneID+".log")
}

func (b *WSLBackend) StatePathLocal(dataDir, paneID string) string {
	return shim.StatePathWin(dataDir, paneID)
}

func (b *WSLBackend) HistoryJSONL() string { return b.cfg.HistoryJSONL }

func (b *WSLBackend) WorkspaceKey(dir string) (string, bool, bool) {
	wsl, err := paths.WinToWSL(dir)
	if err != nil {
		return "", false, false
	}
	return wsl, false, true
}

func (b *WSLBackend) BrainRoot() string         { return b.cfg.BrainRoot }
func (b *WSLBackend) AgyProcessNames() []string { return []string{"wsl.exe"} }
func (b *WSLBackend) GuardPowerShell() bool     { return true }
func (b *WSLBackend) UsesWSLPaths() bool        { return true }

func (b *WSLBackend) CleanupPane(_ string, paneID string, _ uint32) error {
	if b.cfg.KillInWSL == nil || paneID == "" {
		return nil
	}
	return b.cfg.KillInWSL(shim.LogPathWSL(b.cfg.LogDirWSL, paneID))
}
