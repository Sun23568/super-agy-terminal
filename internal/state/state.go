package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// MaxRecentDirs is the default maximum number of persisted recent directories.
const MaxRecentDirs = 30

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

type State struct {
	LastDir           string    `json:"lastDir"`
	RecentDirs        []string  `json:"recentDirs,omitempty"`
	SeededFromHistory bool      `json:"seededFromHistory,omitempty"`
	Snippets          []Snippet `json:"snippets"`
	SnippetsSeeded    bool      `json:"snippetsSeeded,omitempty"`
}

func Load(path string) State {
	var s State
	if data, err := os.ReadFile(path); err == nil {
		json.Unmarshal(data, &s)
	}
	return s
}

// Save writes atomically (temp file + rename).
func Save(path string, s State) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	os.MkdirAll(filepath.Dir(path), 0o755)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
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
