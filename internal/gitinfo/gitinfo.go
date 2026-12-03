package gitinfo

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

const defaultWSLUNCRoot = `\\wsl.localhost\AgentDeck`

// ErrNotRepo indicates the directory does not belong to a Git repository.
var ErrNotRepo = errors.New("not a git repository")

// FindGitDir walks upward from dir looking for .git.
// When .git is a directory it is returned directly; when .git is a file its
// "gitdir: <path>" directive is resolved relative to the directory containing .git.
func FindGitDir(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", ErrNotRepo
	}
	cur := filepath.Clean(dir)
	st, err := os.Stat(cur)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", ErrNotRepo
		}
		return "", err
	}
	if !st.IsDir() {
		return "", ErrNotRepo
	}

	for {
		dotGit := filepath.Join(cur, ".git")
		fi, err := os.Stat(dotGit)
		if err == nil {
			if fi.IsDir() {
				return dotGit, nil
			}
			data, err := os.ReadFile(dotGit)
			if err != nil {
				return "", err
			}
			return parseGitFile(cur, string(data))
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", ErrNotRepo
		}
		cur = parent
	}
}

// Branch reads HEAD inside gitDir, returning the branch name for symbolic refs
// ("ref: refs/heads/<name>") or the 7-character short SHA for a 40-char commit hash.
func Branch(gitDir string) (string, error) {
	if strings.TrimSpace(gitDir) == "" {
		return "", ErrNotRepo
	}
	data, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(string(data))
	if rest, ok := strings.CutPrefix(s, "ref:"); ok {
		ref := strings.TrimSpace(rest)
		name, ok := strings.CutPrefix(ref, "refs/heads/")
		if !ok || name == "" {
			return "", fmt.Errorf("invalid HEAD ref: %q", s)
		}
		return name, nil
	}
	if len(s) == 40 && isHex(s) {
		return s[:7], nil
	}
	return "", fmt.Errorf("unrecognized HEAD: %q", s)
}

func parseGitFile(baseDir, content string) (string, error) {
	line := strings.TrimPrefix(content, "\xef\xbb\xbf")
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	line = strings.TrimSpace(line)
	rest, ok := strings.CutPrefix(line, "gitdir:")
	if !ok {
		return "", ErrNotRepo
	}
	target := strings.TrimSpace(rest)
	if target == "" {
		return "", ErrNotRepo
	}
	return resolveGitDir(baseDir, target), nil
}

func resolveGitDir(baseDir, target string) string {
	return resolveGitDirForOS(runtime.GOOS, baseDir, target)
}

func resolveGitDirForOS(goos, baseDir, target string) string {
	if isWinDriveAbs(target) {
		return cleanWinDrive(target)
	}
	if isUNC(target) {
		return cleanUNC(target)
	}
	if strings.HasPrefix(target, "/") {
		cleaned := path.Clean(strings.ReplaceAll(target, `\`, "/"))
		if goos != "windows" {
			return cleaned
		}
		if strings.HasPrefix(cleaned, "/mnt/") && len(cleaned) >= 6 && isAlpha(cleaned[5]) && (len(cleaned) == 6 || cleaned[6] == '/') {
			drive := strings.ToUpper(cleaned[5:6]) + ":"
			if len(cleaned) == 6 {
				return drive + `\`
			}
			return drive + strings.ReplaceAll(cleaned[6:], "/", `\`)
		}
		root := wslUNCRoot(baseDir)
		if cleaned == "/" {
			return root
		}
		return root + strings.ReplaceAll(cleaned, "/", `\`)
	}
	if isWinDriveAbs(baseDir) {
		return cleanWinDrive(baseDir + `\` + target)
	}
	if isUNC(baseDir) {
		return cleanUNC(baseDir + `\` + target)
	}
	if goos != "windows" && strings.HasPrefix(baseDir, "/") {
		return path.Clean(baseDir + "/" + strings.ReplaceAll(target, `\`, "/"))
	}
	rel := filepath.FromSlash(strings.ReplaceAll(target, `\`, "/"))
	return filepath.Join(baseDir, rel)
}

func wslUNCRoot(baseDir string) string {
	if !isUNC(baseDir) {
		return defaultWSLUNCRoot
	}
	norm := strings.ReplaceAll(strings.TrimLeft(baseDir, `\/`), `\`, "/")
	parts := strings.SplitN(norm, "/", 3)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return defaultWSLUNCRoot
	}
	host, distro := parts[0], parts[1]
	if strings.EqualFold(host, "wsl.localhost") || strings.EqualFold(host, "wsl$") {
		return `\\` + host + `\` + distro
	}
	return defaultWSLUNCRoot
}

func isWinDriveAbs(p string) bool {
	return len(p) >= 3 && isAlpha(p[0]) && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

func isUNC(p string) bool {
	if strings.HasPrefix(p, `\\`) {
		return len(p) == 2 || (p[2] != '\\' && p[2] != '/')
	}
	if strings.HasPrefix(p, `//`) {
		return len(p) == 2 || (p[2] != '/' && p[2] != '\\')
	}
	return false
}

func cleanWinDrive(p string) string {
	drive := strings.ToUpper(p[:1]) + ":"
	rest := path.Clean("/" + strings.ReplaceAll(p[2:], `\`, "/"))
	if rest == "/" {
		return drive + `\`
	}
	return drive + strings.ReplaceAll(rest, "/", `\`)
}

func cleanUNC(p string) string {
	norm := strings.ReplaceAll(strings.TrimLeft(p, `\/`), `\`, "/")
	parts := strings.SplitN(norm, "/", 3)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return `\\` + strings.ReplaceAll(path.Clean(norm), "/", `\`)
	}
	server, share := parts[0], parts[1]
	if len(parts) == 2 || parts[2] == "" {
		return `\\` + server + `\` + share
	}
	sub := path.Clean("/" + parts[2])
	if sub == "/" {
		return `\\` + server + `\` + share
	}
	return `\\` + server + `\` + share + strings.ReplaceAll(sub, "/", `\`)
}

func isAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
