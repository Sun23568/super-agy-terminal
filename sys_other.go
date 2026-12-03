//go:build !windows

package main

import (
	"os"
	"strings"

	"superter/internal/pty"
)

var ptyStart = pty.Start

func killInWSL(sysRoot, distro, logPath string) error { return nil }

func flashTaskbar(className string) error { return nil }

func openURL(u string) error { return nil }

func statWinPath(winPath string) (os.FileInfo, error) {
	for _, prefix := range []string{`\\wsl.localhost\agentdeck`, `\\wsl$\agentdeck`} {
		if len(winPath) >= len(prefix) && strings.EqualFold(winPath[:len(prefix)], prefix) {
			rest := winPath[len(prefix):]
			if rest == "" {
				return os.Stat("/")
			}
			if rest[0] == '\\' || rest[0] == '/' {
				posix := strings.ReplaceAll(rest, `\`, "/")
				return os.Stat(posix)
			}
		}
	}
	if len(winPath) >= 2 && isDriveLetter(winPath[0]) && winPath[1] == ':' && (len(winPath) == 2 || winPath[2] == '\\' || winPath[2] == '/') {
		drive := strings.ToLower(winPath[:1])
		rest := strings.TrimLeft(strings.ReplaceAll(winPath[2:], `\`, "/"), "/")
		if rest == "" {
			return os.Stat("/mnt/" + drive)
		}
		return os.Stat("/mnt/" + drive + "/" + rest)
	}
	if strings.HasPrefix(winPath, `\\`) {
		return nil, os.ErrNotExist
	}
	return os.Stat(winPath)
}

func isDriveLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
