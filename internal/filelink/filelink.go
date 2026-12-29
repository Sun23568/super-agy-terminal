package filelink

import (
	"net/url"
	"path"
	"strconv"
	"strings"
)

const wslUNCPrefix = `\\wsl.localhost\AgentDeck`

var vscodePathEscaper = strings.NewReplacer(
	"%", "%25",
	" ", "%20",
	"#", "%23",
)

// ToWindows converts p into a cleaned Windows absolute path (using backslashes),
// resolving relative paths against baseDir when provided.
func ToWindows(baseDir, p string) (string, bool) {
	return ToWindowsForTerminal(baseDir, p, true)
}

// ToWindowsForTerminal converts p into a cleaned Windows absolute path.
// When allowWSL is false (e.g. native PowerShell mode), POSIX paths starting with "/"
// are not translated to /mnt/... or \\wsl.localhost\AgentDeck\... UNC paths.
func ToWindowsForTerminal(baseDir, p string, allowWSL bool) (string, bool) {
	if p == "" || strings.IndexByte(p, 0) >= 0 {
		return "", false
	}
	if hasFileScheme(p) {
		unwrapped, ok := unwrapFileURL(p)
		if !ok {
			return "", false
		}
		return toWindowsAbs(unwrapped, allowWSL)
	}
	if hasOtherScheme(p) {
		return "", false
	}
	if win, ok := toWindowsAbs(p, allowWSL); ok {
		return win, true
	}
	if strings.HasPrefix(p, "/") && !allowWSL {
		return "", false
	}
	if strings.HasPrefix(p, `\`) || strings.Contains(p, ":") {
		return "", false
	}
	if baseDir == "" || strings.IndexByte(baseDir, 0) >= 0 {
		return "", false
	}
	baseWin, ok := toWindowsBase(baseDir, allowWSL)
	if !ok {
		return "", false
	}
	if isWinDriveAbs(baseWin) {
		return cleanWinDrive(baseWin + `\` + p), true
	}
	if strings.HasPrefix(baseWin, `\\`) {
		return cleanUNC(baseWin + `\` + p)
	}
	return "", false
}

// VSCodeURL builds a vscode://file/ URL for winPath with optional 1-based line and column.
func VSCodeURL(winPath string, line, col int) string {
	slash := strings.ReplaceAll(winPath, `\`, "/")
	escaped := vscodePathEscaper.Replace(slash)
	var u string
	if strings.HasPrefix(escaped, "/") {
		u = "vscode://file" + escaped
	} else {
		u = "vscode://file/" + escaped
	}
	if line > 0 {
		u += ":" + strconv.Itoa(line)
		if col > 0 {
			u += ":" + strconv.Itoa(col)
		}
	}
	return u
}

func toWindowsBase(baseDir string, allowWSL bool) (string, bool) {
	if hasFileScheme(baseDir) {
		unwrapped, ok := unwrapFileURL(baseDir)
		if !ok {
			return "", false
		}
		return toWindowsAbs(unwrapped, allowWSL)
	}
	return toWindowsAbs(baseDir, allowWSL)
}

func toWindowsAbs(p string, allowWSL bool) (string, bool) {
	if isWinDriveAbs(p) {
		return cleanWinDrive(p), true
	}
	if strings.HasPrefix(p, `\\`) {
		return cleanUNC(p)
	}
	if allowWSL && strings.HasPrefix(p, "/") {
		cleaned := path.Clean(p)
		if strings.HasPrefix(cleaned, "/mnt/") && len(cleaned) >= 6 && isAlpha(cleaned[5]) && (len(cleaned) == 6 || cleaned[6] == '/') {
			drive := strings.ToUpper(cleaned[5:6]) + ":"
			if len(cleaned) == 6 {
				return drive + `\`, true
			}
			return drive + strings.ReplaceAll(cleaned[6:], "/", `\`), true
		}
		if cleaned == "/" {
			return wslUNCPrefix, true
		}
		return wslUNCPrefix + strings.ReplaceAll(cleaned, "/", `\`), true
	}
	return "", false
}

func hasFileScheme(p string) bool {
	return len(p) >= 7 && strings.EqualFold(p[:7], "file://")
}

func hasOtherScheme(p string) bool {
	i := strings.Index(p, "://")
	if i < 2 {
		return false
	}
	if !isAlpha(p[0]) {
		return false
	}
	for j := 1; j < i; j++ {
		c := p[j]
		if !isAlpha(c) && !(c >= '0' && c <= '9') && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

func unwrapFileURL(raw string) (string, bool) {
	rest := raw[7:]
	if idx := strings.IndexAny(rest, "?#"); idx >= 0 {
		rest = rest[:idx]
	}
	if rest == "" {
		return "", false
	}
	if len(rest) >= 10 && strings.EqualFold(rest[:10], "localhost/") {
		rest = rest[9:]
	}
	decoded, err := url.PathUnescape(rest)
	if err != nil || decoded == "" || strings.IndexByte(decoded, 0) >= 0 {
		return "", false
	}
	if len(decoded) >= 3 && decoded[0] == '/' && isAlpha(decoded[1]) && decoded[2] == ':' {
		if len(decoded) == 3 {
			return decoded[1:] + `\`, true
		}
		if decoded[3] == '/' || decoded[3] == '\\' {
			return decoded[1:], true
		}
		return "", false
	}
	if strings.HasPrefix(decoded, "/") || isWinDriveAbs(decoded) {
		return decoded, true
	}
	if strings.Contains(decoded, "/") {
		return `\\` + strings.ReplaceAll(decoded, "/", `\`), true
	}
	return "", false
}

func isWinDriveAbs(p string) bool {
	return len(p) >= 3 && isAlpha(p[0]) && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

func cleanWinDrive(p string) string {
	drive := strings.ToUpper(p[:1]) + ":"
	rest := path.Clean("/" + strings.ReplaceAll(p[2:], `\`, "/"))
	if rest == "/" {
		return drive + `\`
	}
	return drive + strings.ReplaceAll(rest, "/", `\`)
}

func cleanUNC(p string) (string, bool) {
	norm := strings.ReplaceAll(strings.TrimLeft(p, `\/`), `\`, "/")
	parts := strings.SplitN(norm, "/", 3)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", false
	}
	server, share := parts[0], parts[1]
	if len(parts) == 2 || parts[2] == "" {
		return `\\` + server + `\` + share, true
	}
	sub := path.Clean("/" + parts[2])
	if sub == "/" {
		return `\\` + server + `\` + share, true
	}
	return `\\` + server + `\` + share + strings.ReplaceAll(sub, "/", `\`), true
}

func isAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
