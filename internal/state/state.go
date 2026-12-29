package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MaxRecentDirs is the default maximum number of persisted recent directories.
const MaxRecentDirs = 30

// FileOpenMode defines how a terminal file or directory link is opened.
type FileOpenMode string

const (
	FileOpenVSCode FileOpenMode = "vscode"
	FileOpenSystem FileOpenMode = "system"
)

// FileOpenRule binds a normalized extension (lowercase, no leading dot) to an open mode.
type FileOpenRule struct {
	Ext  string       `json:"ext"`
	Mode FileOpenMode `json:"mode"`
}

// FileOpenConfig stores user preferences for opening terminal links.
type FileOpenConfig struct {
	DefaultMode FileOpenMode   `json:"defaultMode"`
	DirMode     FileOpenMode   `json:"dirMode"`
	Rules       []FileOpenRule `json:"rules"`
}

var defaultSystemOpenExts = []string{
	// Office & WPS
	"xls", "xlsx", "xlsm", "xlsb", "doc", "docx", "ppt", "pptx", "wps", "et", "dps",
	// PDF
	"pdf",
	// Images
	"png", "jpg", "jpeg", "gif", "bmp", "webp", "ico", "tif", "tiff", "heic",
	// Audio & Video
	"mp3", "wav", "flac", "m4a", "mp4", "mkv", "avi", "mov", "webm",
}

var scriptProtectedExts = map[string]struct{}{
	"bat": {}, "cmd": {}, "ps1": {}, "psm1": {}, "psd1": {},
	"vbs": {}, "vbe": {}, "js": {}, "jse": {}, "wsf": {},
	"wsh": {}, "hta": {}, "reg": {}, "sh": {},
}

var executableBlockedExts = map[string]struct{}{
	"exe": {}, "msi": {}, "msp": {}, "com": {}, "scr": {}, "pif": {},
	"cpl": {}, "msc": {}, "lnk": {}, "url": {}, "inf": {}, "jar": {},
}

// DefaultFileOpenConfig returns a fresh copy of the pre-seeded file open configuration.
func DefaultFileOpenConfig() FileOpenConfig {
	rules := make([]FileOpenRule, len(defaultSystemOpenExts))
	for i, ext := range defaultSystemOpenExts {
		rules[i] = FileOpenRule{Ext: ext, Mode: FileOpenSystem}
	}
	return FileOpenConfig{
		DefaultMode: FileOpenVSCode,
		DirMode:     FileOpenVSCode,
		Rules:       rules,
	}
}

// NormalizeExt trims whitespace, strips a single leading dot, lowercases, and validates ^[a-z0-9]{1,16}$.
func NormalizeExt(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, ".")
	s = strings.ToLower(s)
	if len(s) == 0 || len(s) > 16 {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return "", false
		}
	}
	return s, true
}

// IsScriptProtectedExt reports whether ext must always open in VS Code instead of executing via OS shell.
func IsScriptProtectedExt(ext string) bool {
	norm, ok := NormalizeExt(ext)
	if !ok {
		return false
	}
	_, found := scriptProtectedExts[norm]
	return found
}

// IsExecutableBlockedExt reports whether ext is blocked from launching via OS shell.
func IsExecutableBlockedExt(ext string) bool {
	norm, ok := NormalizeExt(ext)
	if !ok {
		return false
	}
	_, found := executableBlockedExts[norm]
	return found
}

// IsProtectedExt reports whether ext is protected from being set to system default launch.
func IsProtectedExt(ext string) bool {
	return IsScriptProtectedExt(ext) || IsExecutableBlockedExt(ext)
}

func isValidFileOpenMode(m FileOpenMode) bool {
	return m == FileOpenVSCode || m == FileOpenSystem
}

// NormalizeFileOpenConfig strictly validates and normalizes cfg before saving.
func NormalizeFileOpenConfig(cfg FileOpenConfig) (FileOpenConfig, error) {
	if !isValidFileOpenMode(cfg.DefaultMode) {
		return FileOpenConfig{}, fmt.Errorf("无效的默认打开方式：%q", cfg.DefaultMode)
	}
	if !isValidFileOpenMode(cfg.DirMode) {
		return FileOpenConfig{}, fmt.Errorf("无效的文件夹打开方式：%q", cfg.DirMode)
	}
	rules := make([]FileOpenRule, 0, len(cfg.Rules))
	idxByExt := make(map[string]int, len(cfg.Rules))
	for _, r := range cfg.Rules {
		ext, ok := NormalizeExt(r.Ext)
		if !ok {
			return FileOpenConfig{}, fmt.Errorf("无效的文件后缀：%q", r.Ext)
		}
		if !isValidFileOpenMode(r.Mode) {
			return FileOpenConfig{}, fmt.Errorf("无效的打开方式：%q", r.Mode)
		}
		if r.Mode == FileOpenSystem && IsProtectedExt(ext) {
			return FileOpenConfig{}, fmt.Errorf("后缀 .%s 受安全保护，无法设为系统默认程序", ext)
		}
		if idx, exists := idxByExt[ext]; exists {
			rules[idx].Mode = r.Mode
		} else {
			idxByExt[ext] = len(rules)
			rules = append(rules, FileOpenRule{Ext: ext, Mode: r.Mode})
		}
	}
	return FileOpenConfig{
		DefaultMode: cfg.DefaultMode,
		DirMode:     cfg.DirMode,
		Rules:       rules,
	}, nil
}

// SanitizeLoadedFileOpenConfig safely normalizes persisted config, falling back invalid fields.
func SanitizeLoadedFileOpenConfig(cfg FileOpenConfig) FileOpenConfig {
	defMode := cfg.DefaultMode
	if !isValidFileOpenMode(defMode) {
		defMode = FileOpenVSCode
	}
	dirMode := cfg.DirMode
	if !isValidFileOpenMode(dirMode) {
		dirMode = FileOpenVSCode
	}
	rules := make([]FileOpenRule, 0, len(cfg.Rules))
	idxByExt := make(map[string]int, len(cfg.Rules))
	for _, r := range cfg.Rules {
		ext, ok := NormalizeExt(r.Ext)
		if !ok || !isValidFileOpenMode(r.Mode) {
			continue
		}
		if r.Mode == FileOpenSystem && IsProtectedExt(ext) {
			continue
		}
		if idx, exists := idxByExt[ext]; exists {
			rules[idx].Mode = r.Mode
		} else {
			idxByExt[ext] = len(rules)
			rules = append(rules, FileOpenRule{Ext: ext, Mode: r.Mode})
		}
	}
	return FileOpenConfig{
		DefaultMode: defMode,
		DirMode:     dirMode,
		Rules:       rules,
	}
}

// Snippet represents a saved prompt snippet.
type Snippet struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// DefaultSnippets are seeded into state once when SnippetsSeeded is false.
var DefaultSnippets = []Snippet{
	{Title: "继续", Text: "继续"},
	{Title: "运行测试并修复失败项", Text: "运行测试并修复失败项"},
	{Title: "/compact", Text: "/compact"},
}

// ErrCorrupt is returned by LoadWithErr when state.json contains invalid JSON
// and has been moved aside to a .bad-<timestamp> backup.
var ErrCorrupt = errors.New("state file corrupt")

type State struct {
	LastDir           string         `json:"lastDir"`
	RecentDirs        []string       `json:"recentDirs,omitempty"`
	SeededFromHistory bool           `json:"seededFromHistory,omitempty"`
	TerminalMode      string         `json:"terminalMode,omitempty"`
	Snippets          []Snippet      `json:"snippets"`
	SnippetsSeeded    bool           `json:"snippetsSeeded,omitempty"`
	FileOpen          FileOpenConfig `json:"fileOpen,omitempty"`
	FileOpenSeeded    bool           `json:"fileOpenSeeded,omitempty"`
	UpdateProxy       string         `json:"updateProxy,omitempty"`
	SkippedVersion    string         `json:"skippedVersion,omitempty"`
}

// Load loads state from path, ignoring corrupt file errors.
func Load(path string) State {
	s, _ := LoadWithErr(path)
	return s
}

// LoadWithErr reads state from path. If JSON decoding fails, it backs up the
// corrupt file to <path>.bad-<timestamp> and returns ErrCorrupt.
func LoadWithErr(path string) (State, error) {
	var s State
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		bad := fmt.Sprintf("%s.bad-%s", path, time.Now().Format("20060102-150405"))
		_ = os.Rename(path, bad)
		return State{}, fmt.Errorf("%w: backed up to %s", ErrCorrupt, bad)
	}
	return s, nil
}

// Save writes atomically using a unique temp file in the same directory.
func Save(path string, s State) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := func() {
		_ = os.Remove(tmp)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		cleanup()
		return err
	}
	_ = os.Chmod(tmp, 0o644)
	if err := os.Rename(tmp, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

// CleanDir trims surrounding whitespace and paired double quotes, and strips
// trailing path separators while preserving drive roots (e.g. D:\) and "/".
func CleanDir(dir string) string {
	d := strings.TrimSpace(dir)
	if len(d) >= 2 && d[0] == '"' && d[len(d)-1] == '"' {
		d = strings.TrimSpace(d[1 : len(d)-1])
	}
	if d == "" {
		return ""
	}
	if strings.TrimRight(d, "/") == "" {
		return "/"
	}
	if isDriveRoot(d) {
		return d[:2] + `\`
	}
	return strings.TrimRight(d, `/\`)
}

// NormalizeDirKey returns a canonical comparison key for dir (case-insensitive,
// backslashes for Windows paths, preserving "/" for POSIX root).
func NormalizeDirKey(dir string) string {
	d := CleanDir(dir)
	if d == "" || d == "/" {
		return d
	}
	return strings.ToLower(strings.ReplaceAll(d, "/", `\`))
}

// AddRecent cleans dir, moves it to the front of RecentDirs (deduplicating by
// normalized key), truncates to max, and updates LastDir.
func (s *State) AddRecent(dir string, max int) bool {
	if s == nil {
		return false
	}
	cleaned := CleanDir(dir)
	key := NormalizeDirKey(cleaned)
	if key == "" {
		return false
	}
	if max <= 0 {
		max = MaxRecentDirs
	}
	seen := map[string]struct{}{key: {}}
	next := make([]string, 0, max)
	next = append(next, cleaned)
	next = appendUniqueDirs(next, seen, s.RecentDirs, max)
	s.RecentDirs = next
	s.LastDir = cleaned
	return true
}

// RemoveRecent removes entries matching dir by normalized key from RecentDirs.
func (s *State) RemoveRecent(dir string) bool {
	if s == nil {
		return false
	}
	key := NormalizeDirKey(dir)
	if key == "" {
		return false
	}
	next := make([]string, 0, len(s.RecentDirs))
	removed := false
	for _, d := range s.RecentDirs {
		if NormalizeDirKey(d) == key {
			removed = true
			continue
		}
		next = append(next, d)
	}
	if !removed {
		return false
	}
	if len(next) == 0 {
		s.RecentDirs = nil
	} else {
		s.RecentDirs = next
	}
	return true
}

// SeedRecent keeps existing RecentDirs at the front, appends unseen directories
// from dirs deduplicated by normalized key, and caps the list to max without
// overwriting LastDir.
func (s *State) SeedRecent(dirs []string, max int) bool {
	if s == nil {
		return false
	}
	if max <= 0 {
		max = MaxRecentDirs
	}
	seen := make(map[string]struct{}, len(s.RecentDirs)+len(dirs))
	next := make([]string, 0, max)
	next = appendUniqueDirs(next, seen, s.RecentDirs, max)
	next = appendUniqueDirs(next, seen, dirs, max)
	if stringSlicesEqual(s.RecentDirs, next) {
		return false
	}
	if len(next) == 0 {
		s.RecentDirs = nil
	} else {
		s.RecentDirs = next
	}
	return true
}

func isDriveRoot(d string) bool {
	if len(d) < 3 || d[1] != ':' {
		return false
	}
	c := d[0]
	isAlpha := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
	return isAlpha && strings.TrimRight(d[2:], `/\`) == ""
}

func appendUniqueDirs(dst []string, seen map[string]struct{}, dirs []string, max int) []string {
	for _, d := range dirs {
		if len(dst) >= max {
			break
		}
		cleaned := CleanDir(d)
		key := NormalizeDirKey(cleaned)
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		dst = append(dst, cleaned)
	}
	return dst
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
