package filelink

import (
	"errors"
	"strings"

	"superter/internal/state"
)

// OpenAction represents the resolved execution path for opening a terminal link.
type OpenAction string

const (
	OpenActionVSCode  OpenAction = "vscode"
	OpenActionSystem  OpenAction = "system"
	OpenActionBlocked OpenAction = "blocked"
)

// OpenDecision describes how a Windows path should be opened and with what target string.
type OpenDecision struct {
	Action OpenAction
	Target string
}

// ErrBlockedExecutable is returned when opening an executable via OS shell is blocked.
var ErrBlockedExecutable = errors.New("blocked executable system launch")

// ResolveOpenDecision decides whether winPath opens via VS Code, Windows default app, or is blocked.
func ResolveOpenDecision(winPath string, isDir bool, line, col int, cfg state.FileOpenConfig) OpenDecision {
	sanitized := state.SanitizeLoadedFileOpenConfig(cfg)

	if isDir {
		if sanitized.DirMode == state.FileOpenSystem {
			return OpenDecision{Action: OpenActionSystem, Target: winPath}
		}
		return OpenDecision{Action: OpenActionVSCode, Target: VSCodeURL(winPath, 0, 0)}
	}

	ext := winExt(winPath)
	if ext != "" && state.IsScriptProtectedExt(ext) {
		return OpenDecision{Action: OpenActionVSCode, Target: VSCodeURL(winPath, line, col)}
	}

	if line > 0 {
		return OpenDecision{Action: OpenActionVSCode, Target: VSCodeURL(winPath, line, col)}
	}

	mode := resolveMode(ext, sanitized)
	if ext != "" && state.IsExecutableBlockedExt(ext) {
		if mode == state.FileOpenSystem {
			return OpenDecision{Action: OpenActionBlocked, Target: winPath}
		}
		return OpenDecision{Action: OpenActionVSCode, Target: VSCodeURL(winPath, 0, 0)}
	}

	if mode == state.FileOpenSystem {
		return OpenDecision{Action: OpenActionSystem, Target: winPath}
	}
	return OpenDecision{Action: OpenActionVSCode, Target: VSCodeURL(winPath, 0, 0)}
}

func resolveMode(ext string, cfg state.FileOpenConfig) state.FileOpenMode {
	if ext != "" {
		for _, r := range cfg.Rules {
			if r.Ext == ext {
				return r.Mode
			}
		}
	}
	return cfg.DefaultMode
}

// winExt extracts the normalized extension (lowercase, no leading dot) from a Windows path
// without relying on the host OS path separator. Trailing dots and spaces are stripped
// because Win32 ShellExecuteW/CreateFile ignores them when resolving file extensions.
func winExt(winPath string) string {
	base := winPath
	if idx := strings.LastIndexAny(base, `\/`); idx >= 0 {
		base = base[idx+1:]
	}
	base = strings.TrimRight(base, ". ")
	dot := strings.LastIndexByte(base, '.')
	if dot < 0 || dot == len(base)-1 {
		return ""
	}
	ext, ok := state.NormalizeExt(base[dot+1:])
	if !ok {
		return ""
	}
	return ext
}
