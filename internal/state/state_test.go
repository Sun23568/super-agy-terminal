package state

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s", "state.json")
	if Load(p).LastDir != "" {
		t.Fatal("missing file should be empty")
	}

	want := State{
		LastDir:           `D:\project\superTer`,
		RecentDirs:        []string{`D:\project\superTer`, `D:\project\other`},
		SeededFromHistory: true,
	}
	if err := Save(p, want); err != nil {
		t.Fatal(err)
	}
	got := Load(p)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Load() = %#v, want %#v", got, want)
	}

	legacyPath := filepath.Join(t.TempDir(), "legacy.json")
	if err := os.WriteFile(legacyPath, []byte(`{"lastDir":"D:\\legacy\\repo"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	legacy := Load(legacyPath)
	if legacy.LastDir != `D:\legacy\repo` || len(legacy.RecentDirs) != 0 || legacy.SeededFromHistory {
		t.Fatalf("legacy Load() = %#v", legacy)
	}
}

func TestCleanDirAndNormalizeKey(t *testing.T) {
	cleanCases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   \t\n ", ""},
		{`""`, ""},
		{`  "  "  `, ""},
		{`"D:\project\superTer"`, `D:\project\superTer`},
		{`  "D:\project\superTer\"  `, `D:\project\superTer`},
		{`D:\project\superTer\`, `D:\project\superTer`},
		{`D:/project/superTer/`, `D:/project/superTer`},
		{`D:\`, `D:\`},
		{`D:/`, `D:\`},
		{`d:///`, `d:\`},
		{`/`, `/`},
		{`///`, `/`},
		{`/tmp/work/`, `/tmp/work`},
	}
	for _, tc := range cleanCases {
		if got := CleanDir(tc.in); got != tc.want {
			t.Errorf("CleanDir(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	keyCases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{`  "  " `, ""},
		{`D:\Project\superTer\`, `d:\project\superter`},
		{`d:/project/superter`, `d:\project\superter`},
		{`D:\`, `d:\`},
		{`D:/`, `d:\`},
		{`/`, `/`},
		{`///`, `/`},
	}
	for _, tc := range keyCases {
		if got := NormalizeDirKey(tc.in); got != tc.want {
			t.Errorf("NormalizeDirKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAddRecentDeduplicatesMovesToFrontAndCaps(t *testing.T) {
	var s State
	if s.AddRecent("", 3) {
		t.Fatal("AddRecent empty string should return false")
	}
	if s.AddRecent(`  "  " `, 3) {
		t.Fatal("AddRecent whitespace/quotes should return false")
	}

	if !s.AddRecent(`"D:\Project\Alpha\"`, 3) {
		t.Fatal("AddRecent alpha should return true")
	}
	if s.LastDir != `D:\Project\Alpha` {
		t.Fatalf("LastDir = %q, want %q", s.LastDir, `D:\Project\Alpha`)
	}
	if !reflect.DeepEqual(s.RecentDirs, []string{`D:\Project\Alpha`}) {
		t.Fatalf("RecentDirs = %#v", s.RecentDirs)
	}

	s.AddRecent(`D:\Project\Beta`, 3)
	s.AddRecent(`D:\Project\Gamma`, 3)
	if !reflect.DeepEqual(s.RecentDirs, []string{`D:\Project\Gamma`, `D:\Project\Beta`, `D:\Project\Alpha`}) {
		t.Fatalf("RecentDirs = %#v", s.RecentDirs)
	}

	// Duplicate with different case and slash direction moves to front and updates display text.
	if !s.AddRecent(`d:/project/alpha/`, 3) {
		t.Fatal("AddRecent variant should return true")
	}
	if s.LastDir != `d:/project/alpha` {
		t.Fatalf("LastDir = %q, want %q", s.LastDir, `d:/project/alpha`)
	}
	want := []string{`d:/project/alpha`, `D:\Project\Gamma`, `D:\Project\Beta`}
	if !reflect.DeepEqual(s.RecentDirs, want) {
		t.Fatalf("RecentDirs = %#v, want %#v", s.RecentDirs, want)
	}

	// Exceeding max drops the oldest tail entry.
	s.AddRecent(`D:\Project\Delta`, 3)
	want = []string{`D:\Project\Delta`, `d:/project/alpha`, `D:\Project\Gamma`}
	if !reflect.DeepEqual(s.RecentDirs, want) {
		t.Fatalf("RecentDirs after cap = %#v, want %#v", s.RecentDirs, want)
	}
}

func TestRemoveRecent(t *testing.T) {
	s := State{
		LastDir:    `D:\Project\Alpha`,
		RecentDirs: []string{`D:\Project\Alpha`, `D:\Project\Beta`, `D:\Project\Gamma`},
	}

	if s.RemoveRecent(`D:\Project\Missing`) {
		t.Fatal("RemoveRecent missing dir should return false")
	}
	if s.RemoveRecent("") {
		t.Fatal("RemoveRecent empty dir should return false")
	}

	if !s.RemoveRecent(`d:/project/beta/`) {
		t.Fatal("RemoveRecent existing variant should return true")
	}
	want := []string{`D:\Project\Alpha`, `D:\Project\Gamma`}
	if !reflect.DeepEqual(s.RecentDirs, want) {
		t.Fatalf("RecentDirs = %#v, want %#v", s.RecentDirs, want)
	}
}

func TestSeedRecentPreservesExistingOrderAndCaps(t *testing.T) {
	s := State{
		LastDir:    `D:\Project\Current`,
		RecentDirs: []string{`D:\Project\First`, `D:\Project\Second`},
	}

	changed := s.SeedRecent([]string{
		`d:/project/second/`,
		`D:\Project\Third`,
		``,
		`d:/project/third`,
		`D:\Project\Fourth`,
		`D:\Project\Fifth`,
	}, 4)
	if !changed {
		t.Fatal("SeedRecent should report true when new dirs are added")
	}
	if s.LastDir != `D:\Project\Current` {
		t.Fatalf("LastDir overwritten: got %q, want %q", s.LastDir, `D:\Project\Current`)
	}
	want := []string{`D:\Project\First`, `D:\Project\Second`, `D:\Project\Third`, `D:\Project\Fourth`}
	if !reflect.DeepEqual(s.RecentDirs, want) {
		t.Fatalf("RecentDirs = %#v, want %#v", s.RecentDirs, want)
	}

	if s.SeedRecent([]string{`d:/project/first`}, 4) {
		t.Fatal("SeedRecent with only duplicates should return false")
	}
}

func TestLegacyStateWithoutSnippets(t *testing.T) {
	legacyPath := filepath.Join(t.TempDir(), "legacy.json")
	if err := os.WriteFile(legacyPath, []byte(`{"lastDir":"D:\\legacy\\repo"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Load(legacyPath)
	if got.LastDir != `D:\legacy\repo` {
		t.Fatalf("LastDir = %q, want %q", got.LastDir, `D:\legacy\repo`)
	}
	if len(got.Snippets) != 0 {
		t.Fatalf("Snippets = %#v, want empty", got.Snippets)
	}
	if got.SnippetsSeeded {
		t.Fatal("SnippetsSeeded = true, want false")
	}

	p := filepath.Join(t.TempDir(), "state.json")
	want := State{
		LastDir:        `D:\project\superTer`,
		Snippets:       []Snippet{{Title: "build", Text: "go build ./..."}},
		SnippetsSeeded: true,
	}
	if err := Save(p, want); err != nil {
		t.Fatal(err)
	}
	reloaded := Load(p)
	if !reflect.DeepEqual(reloaded, want) {
		t.Fatalf("Load() = %#v, want %#v", reloaded, want)
	}
}
