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
	Key       string    `json:"key"`
	ConvID    string    `json:"convId"`
	Name      string    `json:"name"`
	Color     string    `json:"color"`
	Dir       string    `json:"dir"`
	PaneID    string    `json:"paneId"` // pane that last ran it; used to find leftover agy processes
	CreatedAt time.Time `json:"createdAt"`
	ClosedAt  time.Time `json:"closedAt"`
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

func (s *Store) Path() string { return s.path }

func (s *Store) Upsert(r Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recs[r.Key] = r
	return s.save()
}

func (s *Store) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.recs, key)
	return s.save()
}

func (s *Store) Get(key string) (Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.recs[key]
	return r, ok
}

func (s *Store) List(query string) []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]Record, 0, len(s.recs))
	for _, r := range s.recs {
		if q == "" || strings.Contains(strings.ToLower(r.Name), q) {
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
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
