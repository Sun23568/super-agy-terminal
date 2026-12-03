package paths

import (
	"fmt"
	"os"
	"strings"
)

// WinToWSL converts a Windows drive path like `C:\a\b` to `/mnt/c/a/b`.
func WinToWSL(win string) (string, error) {
	if len(win) < 2 || win[1] != ':' || !isLetter(win[0]) {
		return "", fmt.Errorf("not a drive path: %q", win)
	}
	drive := strings.ToLower(win[:1])
	rest := strings.ReplaceAll(win[2:], `\`, "/")
	rest = strings.TrimRight(rest, "/")
	return "/mnt/" + drive + rest, nil
}

func isLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// DataDir returns %LOCALAPPDATA%\superTer.
func DataDir() string {
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		return JoinWin(v, "superTer")
	}
	return JoinWin(os.Getenv("USERPROFILE"), `AppData\Local\superTer`)
}

// JoinWin joins Windows path segments with backslashes.
func JoinWin(parts ...string) string {
	out := ""
	for _, p := range parts {
		if p == "" {
			continue
		}
		if out == "" {
			out = strings.TrimRight(p, `\`)
			continue
		}
		out += `\` + strings.Trim(p, `\`)
	}
	return out
}
