package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrCorrupt is returned by Open when the file could not be parsed; the store is still usable.
var ErrCorrupt = errors.New("history file corrupt")

type Record struct {
	Key            string    `json:"key"`
	ConvID         string    `json:"convId"`
	Name           string    `json:"name"`
	NameSource     string    `json:"nameSource,omitempty"`
	AutoTitleCount int       `json:"autoTitleCount,omitempty"`
	Color          string    `json:"color"`
	Dir            string    `json:"dir"`
	Terminal       string    `json:"terminal,omitempty"` // "powershell" | "wsl" | "macos" (empty = legacy WSL)
	PaneID         string    `json:"paneId"`             // pane that last ran it; used to find leftover agy processes
	CreatedAt      time.Time `json:"createdAt"`
	ClosedAt       time.Time `json:"closedAt"`
}

type Store struct {
	mu   sync.Mutex
	path string
	recs map[string]Record
}

func Open(path string) (*Store, error) {
	s := &Store{path: path, recs: map[string]Record{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	var list []Record
	if err := json.Unmarshal(data, &list); err != nil {
		bad := fmt.Sprintf("%s.bad-%s", path, time.Now().Format("20060102-150405"))
		os.Rename(path, bad)
		return s, fmt.Errorf("%w: backed up to %s", ErrCorrupt, bad)
	}
	for _, r := range list {
		s.recs[r.Key] = r
	}
	return s, nil
}

func readDisk(path string) (map[string]Record, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var list []Record
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, false
	}
	recs := make(map[string]Record, len(list))
	for _, r := range list {
		recs[r.Key] = r
	}
	return recs, true
}

func (s *Store) Path() string { return s.path }

func (s *Store) Upsert(r Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if disk, ok := readDisk(s.path); ok {
		s.recs = disk
	}
	s.recs[r.Key] = r
	return s.save()
}

func (s *Store) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if disk, ok := readDisk(s.path); ok {
		s.recs = disk
	}
	delete(s.recs, key)
	return s.save()
}

// NormalizeDirKey canonicalizes a record directory for grouping and deletion,
// matching frontend/src/history-groups.ts.
func NormalizeDirKey(dir string) string {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return ""
	}
	if isDriveRoot(trimmed) {
		return strings.ToLower(trimmed[:1]) + `:\`
	}
	if strings.TrimRight(trimmed, "/") == "" {
		return "/"
	}
	s := strings.ReplaceAll(trimmed, "/", `\`)
	s = strings.TrimRight(s, `\`)
	return strings.ToLower(s)
}

func isDriveRoot(s string) bool {
	if len(s) < 3 || s[1] != ':' {
		return false
	}
	c := s[0]
	isAlpha := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
	return isAlpha && strings.TrimRight(s[2:], `/\`) == ""
}

// DeleteByDir deletes all records whose normalized Dir matches dir,
// returning the number of deleted records.
func (s *Store) DeleteByDir(dir string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if disk, ok := readDisk(s.path); ok {
		s.recs = disk
	}
	target := NormalizeDirKey(dir)
	deleted := 0
	for k, r := range s.recs {
		if NormalizeDirKey(r.Dir) == target {
			delete(s.recs, k)
			deleted++
		}
	}
	if deleted == 0 {
		return 0, nil
	}
	if err := s.save(); err != nil {
		return 0, err
	}
	return deleted, nil
}

// DeleteMany deletes all records matching any key in keys,
// returning the number of deleted records.
func (s *Store) DeleteMany(keys []string) (int, error) {
	if len(keys) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if disk, ok := readDisk(s.path); ok {
		s.recs = disk
	}
	deleted := 0
	for _, k := range keys {
		if _, ok := s.recs[k]; ok {
			delete(s.recs, k)
			deleted++
		}
	}
	if deleted == 0 {
		return 0, nil
	}
	if err := s.save(); err != nil {
		return 0, err
	}
	return deleted, nil
}

func (s *Store) Get(key string) (Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if disk, ok := readDisk(s.path); ok {
		s.recs = disk
	}
	r, ok := s.recs[key]
	return r, ok
}

func (s *Store) List(query string) []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	if disk, ok := readDisk(s.path); ok {
		s.recs = disk
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]Record, 0, len(s.recs))
	for _, r := range s.recs {
		if q == "" || strings.Contains(strings.ToLower(r.Name), q) || strings.Contains(strings.ToLower(r.Dir), q) {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ClosedAt.Equal(out[j].ClosedAt) {
			return out[i].ClosedAt.After(out[j].ClosedAt)
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func (s *Store) save() error {
	list := make([]Record, 0, len(s.recs))
	for _, r := range s.recs {
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Key < list[j].Key })
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".history-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
