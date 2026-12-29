package terminal

import (
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Kind identifies a terminal runtime mode (PowerShell, WSL, or future macOS).
type Kind string

const (
	KindPowerShell Kind = "powershell"
	KindWSL        Kind = "wsl"
	KindMacOS      Kind = "macos"
)

// LaunchMode identifies what a pane runs inside its terminal backend.
type LaunchMode string

const (
	LaunchAgy    LaunchMode = "agy"
	LaunchPlain  LaunchMode = "plain"
	LaunchResume LaunchMode = "resume"
)

var (
	ErrUnknownTerminal = errors.New("不支持的终端模式")
	ErrUnavailable     = errors.New("当前终端模式不可用")
	ErrAgyNotFound     = errors.New("未找到原生 agy.exe")
)

// LaunchRequest supplies pane context to a Backend when constructing a PTY launch specification.
type LaunchRequest struct {
	PaneID  string
	Mode    LaunchMode
	Dir     string
	ConvID  string
	DataDir string
	BaseEnv []string
}

// LaunchSpec holds the command line, working directory, and environment passed to pty.Start.
type LaunchSpec struct {
	CmdLine string
	Dir     string
	Env     []string
}

// BackendInfo describes a terminal backend's metadata and runtime availability for the UI.
type BackendInfo struct {
	Kind        Kind   `json:"kind"`
	Label       string `json:"label"`
	Badge       string `json:"badge"`
	PlainLabel  string `json:"plainLabel"`
	Supported   bool   `json:"supported"`
	Available   bool   `json:"available"`
	AgyReady    bool   `json:"agyReady"`
	ShellPath   string `json:"shellPath"`
	AgyPath     string `json:"agyPath"`
	Unavailable string `json:"unavailableReason,omitempty"`
	AgyError    string `json:"agyError,omitempty"`
}

// Backend abstracts all terminal-mode-specific behavior (PowerShell, WSL, and future macOS)
// so pane management, layout, history, and UI stay mode-agnostic.
type Backend interface {
	Kind() Kind
	Info() BackendInfo
	BuildLaunch(req LaunchRequest) (LaunchSpec, error)
	LogPathLocal(dataDir, paneID string) string
	StatePathLocal(dataDir, paneID string) string
	HistoryJSONL() string
	WorkspaceKey(dir string) (key string, caseInsensitive bool, ok bool)
	BrainRoot() string
	AgyProcessNames() []string
	GuardPowerShell() bool
	UsesWSLPaths() bool
	CleanupPane(dataDir, paneID string, rootPID uint32) error
}

// NormalizeKind normalizes a terminal mode string; returns "" if unknown.
func NormalizeKind(raw string) Kind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(KindPowerShell), "ps", "pwsh":
		return KindPowerShell
	case string(KindWSL):
		return KindWSL
	case string(KindMacOS), "darwin":
		return KindMacOS
	default:
		return ""
	}
}

// Registry stores registered terminal backends in display order plus a default backend kind.
type Registry struct {
	mu       sync.RWMutex
	backends map[Kind]Backend
	order    []Kind
	def      Kind
}

// NewRegistry creates a registry with the given default kind and initial backends.
func NewRegistry(defaultKind Kind, backends ...Backend) *Registry {
	r := &Registry{
		backends: make(map[Kind]Backend, len(backends)),
	}
	for _, b := range backends {
		r.Register(b)
	}
	if defaultKind != "" {
		r.def = defaultKind
	}
	return r
}

// Register adds or replaces a backend in the registry.
func (r *Registry) Register(b Backend) {
	if r == nil || b == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	k := b.Kind()
	if _, exists := r.backends[k]; !exists {
		r.order = append(r.order, k)
	}
	r.backends[k] = b
	if r.def == "" {
		r.def = k
	}
}

// Get returns the backend for kind.
func (r *Registry) Get(k Kind) (Backend, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	b, ok := r.backends[k]
	return b, ok
}

// Resolve looks up kind, falling back to the registry default when kind is empty.
func (r *Registry) Resolve(k Kind) (Backend, error) {
	if r == nil {
		return nil, ErrUnknownTerminal
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.backends) == 0 {
		return nil, ErrUnknownTerminal
	}
	if k == "" {
		if b, ok := r.backends[r.def]; ok {
			return b, nil
		}
		if len(r.order) > 0 {
			return r.backends[r.order[0]], nil
		}
		return nil, ErrUnknownTerminal
	}
	b, ok := r.backends[k]
	if !ok {
		return nil, fmt.Errorf("%w：%s", ErrUnknownTerminal, k)
	}
	return b, nil
}

// DefaultKind returns the currently active default terminal kind.
func (r *Registry) DefaultKind() Kind {
	if r == nil {
		return ""
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, ok := r.backends[r.def]; ok {
		return r.def
	}
	if len(r.order) > 0 {
		return r.order[0]
	}
	return ""
}

// SetDefault updates the default terminal kind if it is registered.
func (r *Registry) SetDefault(k Kind) error {
	if r == nil {
		return ErrUnknownTerminal
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.backends[k]; !ok {
		return fmt.Errorf("%w：%s", ErrUnknownTerminal, k)
	}
	r.def = k
	return nil
}

// List returns BackendInfo for all registered backends in registration order.
func (r *Registry) List() []BackendInfo {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	order := append([]Kind(nil), r.order...)
	backends := make([]Backend, 0, len(order))
	for _, k := range order {
		if b, ok := r.backends[k]; ok {
			backends = append(backends, b)
		}
	}
	r.mu.RUnlock()
	out := make([]BackendInfo, 0, len(backends))
	for _, b := range backends {
		out = append(out, b.Info())
	}
	return out
}

// ResolveDefaultKind chooses the initial default terminal kind from persisted state and availability.
func ResolveDefaultKind(saved string, reg *Registry, hasNativeAgy, hasWSLAgy bool) Kind {
	if reg == nil {
		return ""
	}
	if k := NormalizeKind(saved); k != "" {
		if _, ok := reg.Get(k); ok {
			return k
		}
	}
	if _, hasPS := reg.Get(KindPowerShell); hasPS {
		if hasNativeAgy || !hasWSLAgy {
			return KindPowerShell
		}
		if _, hasWSL := reg.Get(KindWSL); hasWSL {
			return KindWSL
		}
		return KindPowerShell
	}
	return reg.DefaultKind()
}
