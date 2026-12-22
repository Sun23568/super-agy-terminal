package state

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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

func TestLoadWithErrBacksUpCorruptFileAndSaveUsesUniqueTemp(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "state.json")
	if err := os.WriteFile(p, []byte("{corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadWithErr(p)
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("LoadWithErr() err = %v, want ErrCorrupt", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	foundBackup := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "state.json.bad-") {
			foundBackup = true
		}
	}
	if !foundBackup {
		t.Fatal("expected corrupt state.json.bad-* backup")
	}

	if err := Save(p, State{LastDir: `D:\ok`, UpdateProxy: "http://127.0.0.1:7897", SkippedVersion: "0.2.0"}); err != nil {
		t.Fatal(err)
	}
	got, err := LoadWithErr(p)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if got.UpdateProxy != "http://127.0.0.1:7897" || got.SkippedVersion != "0.2.0" {
		t.Fatalf("unexpected update fields: %#v", got)
	}
	entries, _ = os.ReadDir(dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp") {
			t.Fatalf("unexpected leftover temp file: %s", e.Name())
		}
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

func TestDefaultFileOpenConfigAndNormalize(t *testing.T) {
	def := DefaultFileOpenConfig()
	if def.DefaultMode != FileOpenVSCode || def.DirMode != FileOpenVSCode {
		t.Fatalf("defaults = (%q, %q), want (vscode, vscode)", def.DefaultMode, def.DirMode)
	}
	wantSystem := []string{
		"xls", "xlsx", "xlsm", "xlsb", "doc", "docx", "ppt", "pptx", "wps", "et", "dps",
		"pdf",
		"png", "jpg", "jpeg", "gif", "bmp", "webp", "ico", "tif", "tiff", "heic",
		"mp3", "wav", "flac", "m4a", "mp4", "mkv", "avi", "mov", "webm",
	}
	got := map[string]FileOpenMode{}
	for _, r := range def.Rules {
		got[r.Ext] = r.Mode
	}
	for _, ext := range wantSystem {
		if got[ext] != FileOpenSystem {
			t.Fatalf("default rule %q = %q, want system", ext, got[ext])
		}
	}
	for _, ext := range []string{"csv", "md", "txt", "html", "svg", "xml"} {
		if _, ok := got[ext]; ok {
			t.Fatalf("borderline ext %q should not be pre-seeded as rule", ext)
		}
	}

	// Normalize deduplicates (last wins), strips leading dot, lowercases.
	norm, err := NormalizeFileOpenConfig(FileOpenConfig{
		DefaultMode: FileOpenSystem,
		DirMode:     FileOpenVSCode,
		Rules: []FileOpenRule{
			{Ext: " .CSV ", Mode: FileOpenVSCode},
			{Ext: "csv", Mode: FileOpenSystem},
			{Ext: ".MD", Mode: FileOpenVSCode},
		},
	})
	if err != nil {
		t.Fatalf("NormalizeFileOpenConfig error: %v", err)
	}
	wantRules := []FileOpenRule{
		{Ext: "csv", Mode: FileOpenSystem},
		{Ext: "md", Mode: FileOpenVSCode},
	}
	if !reflect.DeepEqual(norm.Rules, wantRules) {
		t.Fatalf("Rules = %#v, want %#v", norm.Rules, wantRules)
	}

	// Empty rules slice normalizes to non-nil empty slice.
	emptyCfg, err := NormalizeFileOpenConfig(FileOpenConfig{DefaultMode: FileOpenVSCode, DirMode: FileOpenVSCode})
	if err != nil || emptyCfg.Rules == nil || len(emptyCfg.Rules) != 0 {
		t.Fatalf("empty rules = (%#v, %v), want non-nil empty slice", emptyCfg.Rules, err)
	}

	// Rejects invalid ext, invalid mode, and protected ext set to system.
	for _, bad := range []FileOpenConfig{
		{DefaultMode: "invalid", DirMode: FileOpenVSCode},
		{DefaultMode: FileOpenVSCode, DirMode: "invalid"},
		{DefaultMode: FileOpenVSCode, DirMode: FileOpenVSCode, Rules: []FileOpenRule{{Ext: "a/b", Mode: FileOpenSystem}}},
		{DefaultMode: FileOpenVSCode, DirMode: FileOpenVSCode, Rules: []FileOpenRule{{Ext: "ps1", Mode: FileOpenSystem}}},
		{DefaultMode: FileOpenVSCode, DirMode: FileOpenVSCode, Rules: []FileOpenRule{{Ext: ".EXE", Mode: FileOpenSystem}}},
		{DefaultMode: FileOpenVSCode, DirMode: FileOpenVSCode, Rules: []FileOpenRule{{Ext: "xlsx", Mode: "other"}}},
	} {
		if _, err := NormalizeFileOpenConfig(bad); err == nil {
			t.Fatalf("expected error for %#v", bad)
		}
	}

	// Protected ext with vscode mode is allowed.
	if _, err := NormalizeFileOpenConfig(FileOpenConfig{
		DefaultMode: FileOpenVSCode,
		DirMode:     FileOpenVSCode,
		Rules:       []FileOpenRule{{Ext: "ps1", Mode: FileOpenVSCode}},
	}); err != nil {
		t.Fatalf("protected ext with vscode mode should succeed: %v", err)
	}
}

func TestSanitizeLoadedFileOpenConfig(t *testing.T) {
	got := SanitizeLoadedFileOpenConfig(FileOpenConfig{
		DefaultMode: "corrupt",
		DirMode:     "",
		Rules: []FileOpenRule{
			{Ext: ".XLSX", Mode: FileOpenSystem},
			{Ext: "bad ext", Mode: FileOpenSystem},
			{Ext: "ps1", Mode: FileOpenSystem},
			{Ext: "exe", Mode: FileOpenSystem},
			{Ext: "md", Mode: "unknown"},
		},
	})
	if got.DefaultMode != FileOpenVSCode || got.DirMode != FileOpenVSCode {
		t.Fatalf("sanitized modes = (%q, %q), want (vscode, vscode)", got.DefaultMode, got.DirMode)
	}
	want := []FileOpenRule{{Ext: "xlsx", Mode: FileOpenSystem}}
	if !reflect.DeepEqual(got.Rules, want) {
		t.Fatalf("sanitized rules = %#v, want %#v", got.Rules, want)
	}
}
