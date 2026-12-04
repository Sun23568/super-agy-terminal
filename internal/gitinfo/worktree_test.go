package gitinfo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCommonGitDirAndListWorktrees_MainAndLinked(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	mainGitDir := filepath.Join(repo, ".git")
	subDir := filepath.Join(repo, "cmd", "app")

	wtFeatDir := filepath.Join(repo, ".worktrees", "feat")
	wtFeatGitDir := filepath.Join(mainGitDir, "worktrees", "feat")
	wtFeat2Dir := filepath.Join(repo, ".worktrees", "feat-2")
	wtFeat2GitDir := filepath.Join(mainGitDir, "worktrees", "feat-2")
	staleGitDir := filepath.Join(mainGitDir, "worktrees", "stale")

	for _, d := range []string{mainGitDir, subDir, wtFeatDir, wtFeatGitDir, wtFeat2Dir, wtFeat2GitDir, staleGitDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	write := func(p, content string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write(filepath.Join(mainGitDir, "HEAD"), "ref: refs/heads/main\n")

	// Linked worktree 1: feat
	write(filepath.Join(wtFeatDir, ".git"), "gitdir: "+wtFeatGitDir+"\n")
	write(filepath.Join(wtFeatGitDir, "commondir"), "../..\n")
	write(filepath.Join(wtFeatGitDir, "gitdir"), filepath.Join(wtFeatDir, ".git")+"\n")
	write(filepath.Join(wtFeatGitDir, "HEAD"), "ref: refs/heads/feat/a\n")

	// Linked worktree 2: feat-2
	write(filepath.Join(wtFeat2Dir, ".git"), "gitdir: "+wtFeat2GitDir+"\n")
	write(filepath.Join(wtFeat2GitDir, "commondir"), "../..\n")
	write(filepath.Join(wtFeat2GitDir, "gitdir"), filepath.Join(wtFeat2Dir, ".git")+"\n")
	write(filepath.Join(wtFeat2GitDir, "HEAD"), "ref: refs/heads/feat/b\n")

	// Stale worktree whose working directory does not exist
	write(filepath.Join(staleGitDir, "commondir"), "../..\n")
	write(filepath.Join(staleGitDir, "gitdir"), filepath.Join(repo, ".worktrees", "missing", ".git")+"\n")
	write(filepath.Join(staleGitDir, "HEAD"), "ref: refs/heads/stale\n")

	if got := CommonGitDir(mainGitDir); got != mainGitDir {
		t.Fatalf("CommonGitDir(main) = %q, want %q", got, mainGitDir)
	}
	if got := CommonGitDir(wtFeatGitDir); got != mainGitDir {
		t.Fatalf("CommonGitDir(linked) = %q, want %q", got, mainGitDir)
	}

	// From main repo subdirectory
	startup, items, err := ListWorktrees(subDir)
	if err != nil {
		t.Fatalf("ListWorktrees(subDir) error: %v", err)
	}
	if startup != mainGitDir {
		t.Fatalf("startupGitDir = %q, want %q", startup, mainGitDir)
	}
	if len(items) != 3 {
		t.Fatalf("len(items) = %d (%+v), want 3 (main + 2 valid worktrees)", len(items), items)
	}
	if !items[0].IsMain || items[0].Path != repo || items[0].GitDir != mainGitDir || items[0].Branch != "main" {
		t.Fatalf("items[0] = %+v, want main repo", items[0])
	}
	if items[1].IsMain || items[1].Path != wtFeatDir || items[1].GitDir != wtFeatGitDir || items[1].Branch != "feat/a" {
		t.Fatalf("items[1] = %+v, want feat worktree", items[1])
	}
	if items[2].IsMain || items[2].Path != wtFeat2Dir || items[2].GitDir != wtFeat2GitDir || items[2].Branch != "feat/b" {
		t.Fatalf("items[2] = %+v, want feat-2 worktree", items[2])
	}

	// From linked worktree directly
	startupWt, itemsWt, err := ListWorktrees(wtFeatDir)
	if err != nil {
		t.Fatalf("ListWorktrees(wtFeatDir) error: %v", err)
	}
	if startupWt != wtFeatGitDir {
		t.Fatalf("startupGitDir(wt) = %q, want %q", startupWt, wtFeatGitDir)
	}
	if len(itemsWt) != 3 {
		t.Fatalf("len(itemsWt) = %d, want 3", len(itemsWt))
	}
}

func TestNormalizeMatchKeyAndMatchWorktreePath(t *testing.T) {
	if got, want := NormalizeMatchKey(`D:\Project\superTer\.worktrees\feat\`), NormalizeMatchKey(`/mnt/d/project/superter/.worktrees/feat`); got != want {
		t.Fatalf("drive vs wsl /mnt mismatch: %q vs %q", got, want)
	}
	if got, want := NormalizeMatchKey(`\\wsl.localhost\AgentDeck\home\u\repo\`), NormalizeMatchKey(`/home/u/repo`); got != want {
		t.Fatalf("wsl UNC vs posix mismatch: %q vs %q", got, want)
	}
	if got, want := NormalizeMatchKey(`\\wsl$\Ubuntu\home\u\repo`), NormalizeMatchKey(`/home/u/repo`); got != want {
		t.Fatalf("wsl$ vs posix mismatch: %q vs %q", got, want)
	}
	if !SameGitDir(`D:\Project\repo\.git\worktrees\feat`, `/mnt/d/project/repo/.git/worktrees/feat/`) {
		t.Fatal("SameGitDir should treat equivalent drive and /mnt paths as equal")
	}

	mainRoot := `D:\project\superTer`
	wts := []Worktree{
		{Path: mainRoot, GitDir: `D:\project\superTer\.git`, Branch: "main", IsMain: true},
		{Path: `D:\project\superTer\.worktrees\feat`, GitDir: `D:\project\superTer\.git\worktrees\feat`, Branch: "feat/a", IsMain: false},
		{Path: `D:\project\superTer\.worktrees\feat-2`, GitDir: `D:\project\superTer\.git\worktrees\feat-2`, Branch: "feat/b", IsMain: false},
	}

	cases := []struct {
		raw        string
		wantGitDir string
		wantMain   bool
		wantOK     bool
	}{
		{
			raw:        `/mnt/d/project/superTer/.worktrees/feat-2/app.go`,
			wantGitDir: `D:\project\superTer\.git\worktrees\feat-2`,
			wantMain:   false,
			wantOK:     true,
		},
		{
			raw:        `.worktrees/feat/app.go`,
			wantGitDir: `D:\project\superTer\.git\worktrees\feat`,
			wantMain:   false,
			wantOK:     true,
		},
		{
			raw:        `./.worktrees/feat-2`,
			wantGitDir: `D:\project\superTer\.git\worktrees\feat-2`,
			wantMain:   false,
			wantOK:     true,
		},
		{
			raw:        `D:\project\superTer\app.go`,
			wantGitDir: `D:\project\superTer\.git`,
			wantMain:   true,
			wantOK:     true,
		},
		{
			raw:        `/tmp/other/file.go`,
			wantGitDir: "",
			wantMain:   false,
			wantOK:     false,
		},
	}

	for _, tc := range cases {
		gd, isMain, ok := MatchWorktreePath(tc.raw, mainRoot, wts)
		if gd != tc.wantGitDir || isMain != tc.wantMain || ok != tc.wantOK {
			t.Errorf("MatchWorktreePath(%q) = (%q, %v, %v), want (%q, %v, %v)",
				tc.raw, gd, isMain, ok, tc.wantGitDir, tc.wantMain, tc.wantOK)
		}
	}
}

func TestListWorktrees_KeepsLinkedWorktreeWithUnreadableHEAD(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	mainGitDir := filepath.Join(repo, ".git")
	wtDir := filepath.Join(repo, ".worktrees", "feat-transient")
	wtGitDir := filepath.Join(mainGitDir, "worktrees", "feat-transient")
	for _, d := range []string{mainGitDir, wtDir, wtGitDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(mainGitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+wtGitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtGitDir, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtGitDir, "gitdir"), []byte(filepath.Join(wtDir, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// HEAD is intentionally absent/unreadable right now (atomic replace window).

	_, items, err := ListWorktrees(repo)
	if err != nil {
		t.Fatalf("ListWorktrees error: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("len(items) = %d (%+v), want 2 (transient unreadable HEAD must not drop valid worktree)", len(items), items)
	}
	if items[1].GitDir != wtGitDir || items[1].Path != wtDir || items[1].Branch != "" {
		t.Fatalf("items[1] = %+v, want gitDir=%q path=%q branch=\"\"", items[1], wtGitDir, wtDir)
	}
}
