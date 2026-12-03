package gitinfo

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFindGitDirAndBranch_NormalRepoSubdir(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	gitDir := filepath.Join(repo, ".git")
	subDir := filepath.Join(repo, "a", "b", "c")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	gotGitDir, err := FindGitDir(subDir)
	if err != nil {
		t.Fatalf("FindGitDir(%q) error: %v", subDir, err)
	}
	if gotGitDir != gitDir {
		t.Fatalf("FindGitDir(%q) = %q, want %q", subDir, gotGitDir, gitDir)
	}

	branch, err := Branch(gotGitDir)
	if err != nil {
		t.Fatalf("Branch(%q) error: %v", gotGitDir, err)
	}
	if branch != "main" {
		t.Fatalf("Branch(%q) = %q, want %q", gotGitDir, branch, "main")
	}
}

func TestFindGitDirAndBranch_WorktreeRelativeSlash(t *testing.T) {
	tmp := t.TempDir()
	wtGitDir := filepath.Join(tmp, "main-repo", ".git", "worktrees", "wt-feat")
	wtSub := filepath.Join(tmp, "wt-feat", "pkg", "sub")
	if err := os.MkdirAll(wtGitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wtSub, 0o755); err != nil {
		t.Fatal(err)
	}
	dotGitFile := filepath.Join(tmp, "wt-feat", ".git")
	if err := os.WriteFile(dotGitFile, []byte("gitdir: ../main-repo/.git/worktrees/wt-feat\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtGitDir, "HEAD"), []byte("ref: refs/heads/feat/x\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	gotGitDir, err := FindGitDir(wtSub)
	if err != nil {
		t.Fatalf("FindGitDir(%q) error: %v", wtSub, err)
	}
	if gotGitDir != wtGitDir {
		t.Fatalf("FindGitDir(%q) = %q, want %q", wtSub, gotGitDir, wtGitDir)
	}

	branch, err := Branch(gotGitDir)
	if err != nil {
		t.Fatalf("Branch(%q) error: %v", gotGitDir, err)
	}
	if branch != "feat/x" {
		t.Fatalf("Branch(%q) = %q, want %q", gotGitDir, branch, "feat/x")
	}
}

func TestFindGitDirAndBranch_WorktreeRelativeBackslashAndAbsPaths(t *testing.T) {
	tmp := t.TempDir()
	wtGitDir := filepath.Join(tmp, "main-repo", ".git", "worktrees", "wt-win")
	if err := os.MkdirAll(wtGitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtGitDir, "HEAD"), []byte("ref: refs/heads/fix/win-sep\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Relative backslash gitdir:
	wtRelBackslash := filepath.Join(tmp, "wt-rel-bs")
	if err := os.MkdirAll(wtRelBackslash, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtRelBackslash, ".git"), []byte("gitdir: ..\\main-repo\\.git\\worktrees\\wt-win\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gotRel, err := FindGitDir(wtRelBackslash)
	if err != nil {
		t.Fatalf("FindGitDir(rel backslash) error: %v", err)
	}
	if gotRel != wtGitDir {
		t.Fatalf("FindGitDir(rel backslash) = %q, want %q", gotRel, wtGitDir)
	}
	if b, err := Branch(gotRel); err != nil || b != "fix/win-sep" {
		t.Fatalf("Branch(%q) = (%q, %v), want (\"fix/win-sep\", nil)", gotRel, b, err)
	}

	// Absolute POSIX path gitdir:
	wtAbsPosix := filepath.Join(tmp, "wt-abs-posix")
	if err := os.MkdirAll(wtAbsPosix, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtAbsPosix, ".git"), []byte("gitdir: "+wtGitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gotPosix, err := FindGitDir(wtAbsPosix)
	if err != nil || gotPosix != wtGitDir {
		t.Fatalf("FindGitDir(abs posix) = (%q, %v), want (%q, nil)", gotPosix, err, wtGitDir)
	}

	// Absolute Windows paths (both backslashes, forward slashes, and UNC) tested on Linux:
	winCases := []struct {
		name   string
		gitdir string
		want   string
	}{
		{
			name:   "drive-backslash",
			gitdir: `gitdir: D:\project\repo\.git\worktrees\wt1`,
			want:   `D:\project\repo\.git\worktrees\wt1`,
		},
		{
			name:   "drive-slash",
			gitdir: `gitdir: D:/project/repo/wt/../.git/worktrees/wt1/`,
			want:   `D:\project\repo\.git\worktrees\wt1`,
		},
		{
			name:   "unc",
			gitdir: `gitdir: \\server\share\repo\.git\worktrees\wt1\`,
			want:   `\\server\share\repo\.git\worktrees\wt1`,
		},
	}
	for _, tc := range winCases {
		dir := filepath.Join(tmp, "wt-"+tc.name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".git"), []byte(tc.gitdir+"\r\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := FindGitDir(dir)
		if err != nil {
			t.Fatalf("%s: FindGitDir error: %v", tc.name, err)
		}
		if got != tc.want {
			t.Fatalf("%s: FindGitDir = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestBranch_DetachedHEADReturnsShortSHA(t *testing.T) {
	gitDir := t.TempDir()
	sha := "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678"
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte(sha+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := Branch(gitDir)
	if err != nil {
		t.Fatalf("Branch(detached) error: %v", err)
	}
	if got != "a1b2c3d" {
		t.Fatalf("Branch(detached) = %q, want %q", got, "a1b2c3d")
	}
}

func TestFindGitDir_NotRepoAndEmptyAndMissing(t *testing.T) {
	notRepo := filepath.Join(t.TempDir(), "plain", "nested")
	if err := os.MkdirAll(notRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := FindGitDir(notRepo); !errors.Is(err, ErrNotRepo) {
		t.Fatalf("FindGitDir(notRepo) err = %v, want ErrNotRepo", err)
	}

	for _, empty := range []string{"", "   \t\n "} {
		if _, err := FindGitDir(empty); !errors.Is(err, ErrNotRepo) {
			t.Fatalf("FindGitDir(%q) err = %v, want ErrNotRepo", empty, err)
		}
	}

	// Nonexistent directory inside a real git repo must still return ErrNotRepo.
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(repo, "does-not-exist")
	if _, err := FindGitDir(missing); !errors.Is(err, ErrNotRepo) {
		t.Fatalf("FindGitDir(missing) err = %v, want ErrNotRepo", err)
	}

	// Malformed .git file without gitdir: prefix returns ErrNotRepo.
	bad := filepath.Join(t.TempDir(), "bad")
	if err := os.MkdirAll(bad, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad, ".git"), []byte("not-a-gitfile\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := FindGitDir(bad); !errors.Is(err, ErrNotRepo) {
		t.Fatalf("FindGitDir(malformed .git) err = %v, want ErrNotRepo", err)
	}
}

func TestBranch_InvalidHEAD(t *testing.T) {
	gitDir := t.TempDir()
	// Missing HEAD
	if _, err := Branch(gitDir); err == nil {
		t.Fatal("Branch(missing HEAD) = nil, want error")
	}

	for _, invalid := range []string{"", "ref: refs/heads/\n", "not-a-sha\n", "1234567\n"} {
		if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte(invalid), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, err := Branch(gitDir); err == nil {
			t.Fatalf("Branch(%q) = %q, nil; want error", invalid, got)
		}
	}
}

func TestResolveGitDirForOS_WindowsWSLAndCrossFormat(t *testing.T) {
	cases := []struct {
		name    string
		goos    string
		baseDir string
		target  string
		want    string
	}{
		{
			name:    "windows-wsl-mnt-drive-subpath-from-win-base",
			goos:    "windows",
			baseDir: `D:\project\wt1`,
			target:  "/mnt/d/project/repo/.git/worktrees/wt1",
			want:    `D:\project\repo\.git\worktrees\wt1`,
		},
		{
			name:    "windows-wsl-mnt-drive-subpath-from-wsl-unc-base",
			goos:    "windows",
			baseDir: `\\wsl.localhost\Ubuntu\home\u\wt1`,
			target:  "/mnt/d/project/repo/.git/worktrees/wt1",
			want:    `D:\project\repo\.git\worktrees\wt1`,
		},
		{
			name:    "windows-wsl-mnt-drive-root",
			goos:    "windows",
			baseDir: `D:\project\wt1`,
			target:  "/mnt/c",
			want:    `C:\`,
		},
		{
			name:    "windows-wsl-mnt-drive-root-trailing-slash",
			goos:    "windows",
			baseDir: `D:\project\wt1`,
			target:  "/mnt/c/",
			want:    `C:\`,
		},
		{
			name:    "windows-wsl-home-with-win-drive-base-defaults-agentdeck",
			goos:    "windows",
			baseDir: `D:\project\wt1`,
			target:  "/home/agentdeck/repo/.git/worktrees/wt1",
			want:    `\\wsl.localhost\AgentDeck\home\agentdeck\repo\.git\worktrees\wt1`,
		},
		{
			name:    "windows-wsl-home-with-wsl-localhost-ubuntu-base",
			goos:    "windows",
			baseDir: `\\wsl.localhost\Ubuntu\home\u\wt1`,
			target:  "/home/agentdeck/repo/.git/worktrees/wt1",
			want:    `\\wsl.localhost\Ubuntu\home\agentdeck\repo\.git\worktrees\wt1`,
		},
		{
			name:    "windows-wsl-home-with-wsl-dollar-distro-base",
			goos:    "windows",
			baseDir: `\\wsl$\Debian\home\u\wt1`,
			target:  "/home/agentdeck/repo/.git/worktrees/wt1",
			want:    `\\wsl$\Debian\home\agentdeck\repo\.git\worktrees\wt1`,
		},
		{
			name:    "windows-wsl-home-with-non-wsl-unc-base-defaults-agentdeck",
			goos:    "windows",
			baseDir: `\\fileserver\share\wt1`,
			target:  "/home/agentdeck/repo/.git/worktrees/wt1",
			want:    `\\wsl.localhost\AgentDeck\home\agentdeck\repo\.git\worktrees\wt1`,
		},
		{
			name:    "windows-wsl-mnt-non-drive-name-stays-wsl-unc",
			goos:    "windows",
			baseDir: `D:\project\wt1`,
			target:  "/mnt/wslg/repo/.git",
			want:    `\\wsl.localhost\AgentDeck\mnt\wslg\repo\.git`,
		},
		{
			name:    "windows-relative-from-drive-base",
			goos:    "windows",
			baseDir: `D:\project\wt1`,
			target:  "../repo/.git/worktrees/wt1",
			want:    `D:\project\repo\.git\worktrees\wt1`,
		},
		{
			name:    "windows-relative-from-wsl-unc-base",
			goos:    "windows",
			baseDir: `\\wsl.localhost\Ubuntu\home\u\wt1`,
			target:  `..\repo\.git\worktrees\wt1`,
			want:    `\\wsl.localhost\Ubuntu\home\u\repo\.git\worktrees\wt1`,
		},
		{
			name:    "windows-drive-target",
			goos:    "windows",
			baseDir: `D:\project\wt1`,
			target:  `d:/project/repo/wt/../.git/worktrees/wt1/`,
			want:    `D:\project\repo\.git\worktrees\wt1`,
		},
		{
			name:    "linux-keeps-posix-mnt-and-home-unchanged",
			goos:    "linux",
			baseDir: "/tmp/wt1",
			target:  "/mnt/d/project/repo/.git/worktrees/wt1",
			want:    "/mnt/d/project/repo/.git/worktrees/wt1",
		},
		{
			name:    "linux-keeps-posix-home-unchanged",
			goos:    "linux",
			baseDir: "/tmp/wt1",
			target:  "/home/agentdeck/repo/.git/worktrees/wt1",
			want:    "/home/agentdeck/repo/.git/worktrees/wt1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveGitDirForOS(tc.goos, tc.baseDir, tc.target)
			if got != tc.want {
				t.Fatalf("resolveGitDirForOS(%q, %q, %q) = %q, want %q", tc.goos, tc.baseDir, tc.target, got, tc.want)
			}
		})
	}
}
