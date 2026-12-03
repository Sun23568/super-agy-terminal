package history

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func tm(h int) time.Time { return time.Date(2026, 12, 1, h, 0, 0, 0, time.UTC) }

func open(t *testing.T) (*Store, string) {
	p := filepath.Join(t.TempDir(), "history.json")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	return s, p
}

func TestUpsertAndListOrder(t *testing.T) {
	s, _ := open(t)
	s.Upsert(Record{Key: "a", Name: "a", ClosedAt: tm(10)})
	s.Upsert(Record{Key: "b", Name: "b", ClosedAt: tm(11)})
	l := s.List("")
	if len(l) != 2 || l[0].Key != "b" || l[1].Key != "a" {
		t.Fatalf("%+v", l)
	}
}

func TestUpsertOverwritesSameKey(t *testing.T) {
	s, _ := open(t)
	s.Upsert(Record{Key: "a", Name: "old"})
	s.Upsert(Record{Key: "a", Name: "new"})
	l := s.List("")
	if len(l) != 1 || l[0].Name != "new" {
		t.Fatalf("%+v", l)
	}
}

func TestListFiltersByName(t *testing.T) {
	s, _ := open(t)
	s.Upsert(Record{Key: "1", Name: "支付接口重构"})
	s.Upsert(Record{Key: "2", Name: "日志排查"})
	s.Upsert(Record{Key: "3", Name: "superTer"})
	if l := s.List("支付"); len(l) != 1 || l[0].Key != "1" {
		t.Fatalf("%+v", l)
	}
	if l := s.List("SUPER"); len(l) != 1 || l[0].Key != "3" {
		t.Fatalf("%+v", l)
	}
}

func TestPersistAcrossOpen(t *testing.T) {
	s, p := open(t)
	s.Upsert(Record{Key: "c1", ConvID: "c1", Name: "n", Color: "#fff", Dir: `D:\x`, ClosedAt: tm(9)})
	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := s2.Get("c1")
	if !ok || r.Name != "n" || !r.ClosedAt.Equal(tm(9)) || r.Dir != `D:\x` {
		t.Fatalf("%+v %v", r, ok)
	}
}

func TestDelete(t *testing.T) {
	s, p := open(t)
	s.Upsert(Record{Key: "a"})
	if err := s.Delete("a"); err != nil {
		t.Fatal(err)
	}
	s2, _ := Open(p)
	if _, ok := s2.Get("a"); ok {
		t.Fatal("still present")
	}
}

func TestCorruptFileReturnsError(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "history.json")
	os.WriteFile(p, []byte("{"), 0o644)
	s, err := Open(p)
	if !errors.Is(err, ErrCorrupt) || s == nil {
		t.Fatalf("err=%v s=%v", err, s)
	}
	m, _ := filepath.Glob(filepath.Join(dir, "history.json.bad-*"))
	if len(m) != 1 {
		t.Fatalf("backup not found: %v", m)
	}
	if err := s.Upsert(Record{Key: "x"}); err != nil {
		t.Fatal(err)
	}
}
