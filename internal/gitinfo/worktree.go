package gitinfo

import (
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Worktree describes a Git working tree belonging to a repository.
type Worktree struct {
	Path   string
	GitDir string
	Branch string
	IsMain bool
}

// CommonGitDir resolves the shared repository .git directory for gitDir.
// For a linked worktree gitdir (e.g. .git/worktrees/<name>), it follows the commondir file.
func CommonGitDir(gitDir string) string {
	cleaned := strings.TrimSpace(gitDir)
	if cleaned == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(cleaned, "commondir"))
	if err != nil {
		return filepath.Clean(cleaned)
	}
	line := firstLine(string(data))
	if line == "" {
		return filepath.Clean(cleaned)
	}
	return resolveGitDir(cleaned, line)
}

// ListWorktrees discovers the startup gitDir for dir and enumerates the main
// working tree (when present) followed by all valid linked worktrees sorted by path.
func ListWorktrees(dir string) (string, []Worktree, error) {
	startupGitDir, err := FindGitDir(dir)
	if err != nil {
		return "", nil, err
	}
	commonDir := CommonGitDir(startupGitDir)

	var items []Worktree
	if strings.EqualFold(filepath.Base(commonDir), ".git") {
		mainRoot := filepath.Dir(commonDir)
		if st, err := os.Stat(mainRoot); err == nil && st.IsDir() {
			branch, _ := Branch(commonDir)
			items = append(items, Worktree{
				Path:   mainRoot,
				GitDir: commonDir,
				Branch: branch,
				IsMain: true,
			})
		}
	}

	wtBase := filepath.Join(commonDir, "worktrees")
	entries, err := os.ReadDir(wtBase)
	if err == nil {
		var linked []Worktree
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			wtGitDir := filepath.Join(wtBase, ent.Name())
			rawGitDirFile, err := os.ReadFile(filepath.Join(wtGitDir, "gitdir"))
			if err != nil {
				continue
			}
			target := firstLine(string(rawGitDirFile))
			if target == "" {
				continue
			}
			dotGitPath := resolveGitDir(wtGitDir, target)
			wtPath := stripTrailingDotGit(dotGitPath)
			if wtPath == "" {
				continue
			}
			st, err := os.Stat(wtPath)
			if err != nil || !st.IsDir() {
				continue
			}
			branch, err := Branch(wtGitDir)
			if err != nil {
				continue
			}
			linked = append(linked, Worktree{
				Path:   wtPath,
				GitDir: wtGitDir,
				Branch: branch,
				IsMain: false,
			})
		}
		sort.Slice(linked, func(i, j int) bool {
			ki, kj := NormalizeMatchKey(linked[i].Path), NormalizeMatchKey(linked[j].Path)
			if ki != kj {
				return ki < kj
			}
			return linked[i].GitDir < linked[j].GitDir
		})
		items = append(items, linked...)
	}

	return startupGitDir, items, nil
}

// NormalizeMatchKey converts Windows drive paths, WSL /mnt/<drive> paths,
// WSL UNC paths (\\wsl.localhost\<distro>\... / \\wsl$\<distro>\...), and POSIX paths
// into a canonical lowercase forward-slash comparison key.
func NormalizeMatchKey(p string) string {
	s := trimQuotes(strings.TrimSpace(p))
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, `\`, "/")

	// Windows drive path: D:/a/b or D:
	if len(s) >= 2 && isAlpha(s[0]) && s[1] == ':' && (len(s) == 2 || s[2] == '/') {
		drive := strings.ToLower(s[:1])
		rest := "/"
		if len(s) > 2 {
			rest = path.Clean("/" + s[2:])
		}
		if rest == "/" {
			return "drive:" + drive
		}
		return "drive:" + drive + strings.ToLower(rest)
	}

	// WSL UNC path: //wsl.localhost/<distro>/... or //wsl$/<distro>/...
	if strings.HasPrefix(s, "//") {
		trimmed := strings.TrimLeft(s, "/")
		parts := strings.SplitN(trimmed, "/", 3)
		if len(parts) >= 2 && (strings.EqualFold(parts[0], "wsl.localhost") || strings.EqualFold(parts[0], "wsl$")) {
			sub := "/"
			if len(parts) == 3 && parts[2] != "" {
				sub = path.Clean("/" + parts[2])
			}
			return normalizePosixKey(sub)
		}
		return "//" + strings.ToLower(path.Clean(trimmed))
	}

	if strings.HasPrefix(s, "/") {
		return normalizePosixKey(path.Clean(s))
	}

	cleaned := strings.ToLower(path.Clean(s))
	if cleaned == "." {
		return ""
	}
	return strings.TrimRight(cleaned, "/")
}

func normalizePosixKey(cleaned string) string {
	low := strings.ToLower(cleaned)
	if strings.HasPrefix(low, "/mnt/") && len(low) >= 6 && isAlpha(low[5]) && (len(low) == 6 || low[6] == '/') {
		drive := low[5:6]
		if len(low) == 6 {
			return "drive:" + drive
		}
		rest := strings.TrimRight(low[6:], "/")
		if rest == "" {
			return "drive:" + drive
		}
		return "drive:" + drive + rest
	}
	if low == "/" {
		return "/"
	}
	return strings.TrimRight(low, "/")
}

// SameGitDir reports whether two gitDir paths refer to the same directory across formats.
func SameGitDir(a, b string) bool {
	ka, kb := NormalizeMatchKey(a), NormalizeMatchKey(b)
	return ka != "" && ka == kb
}

// MatchWorktreePath resolves rawPath (resolving relative paths against mainRoot)
// and finds the most specific matching worktree by path boundary.
func MatchWorktreePath(rawPath, mainRoot string, worktrees []Worktree) (string, bool, bool) {
	p := trimQuotes(strings.TrimSpace(rawPath))
	if p == "" || len(worktrees) == 0 {
		return "", false, false
	}

	candidate := p
	if !isAbsAnyFormat(p) {
		if strings.TrimSpace(mainRoot) == "" {
			return "", false, false
		}
		candidate = strings.TrimRight(mainRoot, `/\`) + "/" + strings.ReplaceAll(p, `\`, "/")
	}

	key := NormalizeMatchKey(candidate)
	if key == "" {
		return "", false, false
	}

	bestIdx := -1
	bestLen := -1
	for i, wt := range worktrees {
		wtKey := NormalizeMatchKey(wt.Path)
		if wtKey == "" {
			continue
		}
		if pathWithin(key, wtKey) && len(wtKey) > bestLen {
			bestLen = len(wtKey)
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return "", false, false
	}
	return worktrees[bestIdx].GitDir, worktrees[bestIdx].IsMain, true
}

func pathWithin(targetKey, rootKey string) bool {
	if targetKey == rootKey {
		return true
	}
	if rootKey == "/" {
		return strings.HasPrefix(targetKey, "/")
	}
	return strings.HasPrefix(targetKey, rootKey+"/")
}

func isAbsAnyFormat(p string) bool {
	return isWinDriveAbs(p) || isUNC(p) || strings.HasPrefix(p, "/")
}

func trimQuotes(s string) string {
	for len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

func firstLine(content string) string {
	line := strings.TrimPrefix(content, "\xef\xbb\xbf")
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	return strings.TrimSpace(line)
}

func stripTrailingDotGit(p string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(p), `/\`)
	if trimmed == "" {
		return ""
	}
	if strings.EqualFold(filepath.Base(trimmed), ".git") {
		parent := filepath.Dir(trimmed)
		if parent == trimmed {
			return ""
		}
		return parent
	}
	return trimmed
}
