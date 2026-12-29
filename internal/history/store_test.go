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

func TestMultiInstanceUpsertPreservesOtherInstanceRecords(t *testing.T) {
	s1, p := open(t)
	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := s1.Upsert(Record{Key: "a", Name: "first", ClosedAt: tm(10)}); err != nil {
		t.Fatal(err)
	}
	if err := s2.Upsert(Record{Key: "b", Name: "second", ClosedAt: tm(11)}); err != nil {
		t.Fatal(err)
	}
	l1 := s1.List("")
	if len(l1) != 2 || l1[0].Key != "b" || l1[1].Key != "a" {
		t.Fatalf("s1.List=%+v", l1)
	}
	s3, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	l3 := s3.List("")
	if len(l3) != 2 || l3[0].Key != "b" || l3[1].Key != "a" {
		t.Fatalf("s3.List=%+v", l3)
	}
}

func TestMultiInstanceDeletePreservesOtherInstanceRecords(t *testing.T) {
	s1, p := open(t)
	if err := s1.Upsert(Record{Key: "a", Name: "first", ClosedAt: tm(10)}); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.Upsert(Record{Key: "b", Name: "second", ClosedAt: tm(11)}); err != nil {
		t.Fatal(err)
	}
	if err := s1.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Get("a"); ok {
		t.Fatal("a should be deleted")
	}
	if _, ok := s1.Get("b"); !ok {
		t.Fatal("b should be preserved after s1.Delete(a)")
	}
}

func TestPersistNameSourceAndLegacyDefaults(t *testing.T) {
	s, p := open(t)
	if err := s.Upsert(Record{
		Key:            "c-auto",
		ConvID:         "c-auto",
		Name:           "自动标题",
		NameSource:     "auto",
		AutoTitleCount: 2,
		Dir:            `D:\project\superTer`,
		ClosedAt:       tm(10),
	}); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	rec, ok := s2.Get("c-auto")
	if !ok || rec.NameSource != "auto" || rec.AutoTitleCount != 2 {
		t.Fatalf("loaded = %+v ok=%v", rec, ok)
	}

	legacyPath := filepath.Join(t.TempDir(), "legacy-history.json")
	legacyJSON := `[{"key":"c-old","convId":"c-old","name":"superTer","color":"#fff","dir":"D:\\project\\superTer","paneId":"p1","createdAt":"2026-12-01T08:00:00Z","closedAt":"2026-12-01T09:00:00Z"}]`
	if err := os.WriteFile(legacyPath, []byte(legacyJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	sLegacy, err := Open(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	oldRec, ok := sLegacy.Get("c-old")
	if !ok || oldRec.Name != "superTer" || oldRec.NameSource != "" || oldRec.AutoTitleCount != 0 || oldRec.Terminal != "" {
		t.Fatalf("legacy = %+v ok=%v", oldRec, ok)
	}

	// PowerShell records persist Terminal="powershell" alongside legacy WSL records.
	if err := sLegacy.Upsert(Record{
		Key:      "c-ps",
		ConvID:   "c-ps",
		Name:     "PS 会话",
		Dir:      `D:\我的 项目\demo`,
		Terminal: "powershell",
		ClosedAt: tm(12),
	}); err != nil {
		t.Fatal(err)
	}
	sBoth, err := Open(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	psRec, ok := sBoth.Get("c-ps")
	if !ok || psRec.Terminal != "powershell" {
		t.Fatalf("psRec = %+v ok=%v", psRec, ok)
	}
	if _, ok := sBoth.Get("c-old"); !ok {
		t.Fatal("legacy WSL record should remain readable alongside PowerShell records")
	}
}

func TestNormalizeDirKey(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`D:\Project\superTer\`, `d:\project\superter`},
		{`d:/project/superter`, `d:\project\superter`},
		{`D:\`, `d:\`},
		{`d:/`, `d:\`},
		{`/`, `/`},
		{`///`, `/`},
		{`/mnt/d/project/superTer/`, `\mnt\d\project\superter`},
		{``, ``},
		{`   `, ``},
	}
	for _, tc := range cases {
		if got := NormalizeDirKey(tc.in); got != tc.want {
			t.Errorf("NormalizeDirKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDeleteByDir(t *testing.T) {
	s, p := open(t)
	s.Upsert(Record{Key: "a1", Name: "a1", Dir: `D:\Project\alpha`, ClosedAt: tm(10)})
	s.Upsert(Record{Key: "a2", Name: "a2", Dir: `d:/project/alpha/`, ClosedAt: tm(11)})
	s.Upsert(Record{Key: "sub", Name: "sub", Dir: `D:\project\alpha\sub`, ClosedAt: tm(12)})
	s.Upsert(Record{Key: "b1", Name: "b1", Dir: `D:\project\beta`, ClosedAt: tm(13)})
	s.Upsert(Record{Key: "u1", Name: "u1", Dir: "", ClosedAt: tm(14)})
	s.Upsert(Record{Key: "u2", Name: "u2", Dir: "   ", ClosedAt: tm(15)})

	n, err := s.DeleteByDir(`D:\project\alpha`)
	if err != nil || n != 2 {
		t.Fatalf("DeleteByDir(alpha) = (%d, %v), want (2, nil)", n, err)
	}
	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Get("a1"); ok {
		t.Fatal("a1 should be deleted")
	}
	if _, ok := s2.Get("a2"); ok {
		t.Fatal("a2 should be deleted")
	}
	if _, ok := s2.Get("sub"); !ok {
		t.Fatal("subdirectory record sub should be preserved")
	}
	if _, ok := s2.Get("b1"); !ok {
		t.Fatal("b1 should be preserved")
	}

	// Delete empty/whitespace dir group ("未指定目录")
	n, err = s.DeleteByDir("")
	if err != nil || n != 2 {
		t.Fatalf("DeleteByDir('') = (%d, %v), want (2, nil)", n, err)
	}
	if l := s.List(""); len(l) != 2 {
		t.Fatalf("remaining = %+v, want 2 records (sub, b1)", l)
	}

	// Non-matching directory is a no-op
	n, err = s.DeleteByDir(`D:\project\missing`)
	if err != nil || n != 0 {
		t.Fatalf("DeleteByDir(missing) = (%d, %v), want (0, nil)", n, err)
	}
}

func TestDeleteByDirMultiInstance(t *testing.T) {
	s1, p := open(t)
	s1.Upsert(Record{Key: "a1", Dir: `D:\project\alpha`, ClosedAt: tm(10)})
	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	s2.Upsert(Record{Key: "a2", Dir: `d:/project/alpha/`, ClosedAt: tm(11)})
	s2.Upsert(Record{Key: "b1", Dir: `D:\project\beta`, ClosedAt: tm(12)})

	n, err := s1.DeleteByDir(`D:\project\alpha`)
	if err != nil || n != 2 {
		t.Fatalf("DeleteByDir(alpha) = (%d, %v), want (2, nil)", n, err)
	}
	if _, ok := s2.Get("b1"); !ok {
		t.Fatal("b1 from other instance should be preserved")
	}
	if _, ok := s2.Get("a2"); ok {
		t.Fatal("a2 in deleted dir should be removed")
	}
}

func TestDeleteMany(t *testing.T) {
	s1, p := open(t)
	s1.Upsert(Record{Key: "k1", Dir: `D:\project\alpha`, ClosedAt: tm(10)})
	s1.Upsert(Record{Key: "k2", Dir: `D:\project\alpha`, ClosedAt: tm(11)})
	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	s2.Upsert(Record{Key: "k3", Dir: `D:\project\alpha`, ClosedAt: tm(12)})

	n, err := s1.DeleteMany(nil)
	if err != nil || n != 0 {
		t.Fatalf("DeleteMany(nil) = (%d, %v), want (0, nil)", n, err)
	}
	n, err = s1.DeleteMany([]string{"k1", "k2", "missing"})
	if err != nil || n != 2 {
		t.Fatalf("DeleteMany = (%d, %v), want (2, nil)", n, err)
	}
	s3, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	l := s3.List("")
	if len(l) != 1 || l[0].Key != "k3" {
		t.Fatalf("remaining = %+v, want [k3]", l)
	}
}
