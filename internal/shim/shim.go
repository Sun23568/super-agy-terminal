package shim

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"

	"superter/internal/paths"
)

// LocateAgy finds agy.cmd in a Windows PATH value, skipping skipDir.
func LocateAgy(pathEnv, skipDir, fallback string, exists func(string) bool) string {
	skip := normDir(skipDir)
	for _, d := range strings.Split(pathEnv, ";") {
		d = strings.Trim(strings.TrimSpace(d), `"`)
		if d == "" || normDir(d) == skip {
			continue
		}
		c := paths.JoinWin(d, "agy.cmd")
		if exists(c) {
			return c
		}
	}
	return fallback
}

func normDir(d string) string { return strings.ToLower(strings.TrimRight(d, `\/`)) }

// Content returns the shim agy.cmd text (CRLF).
func Content(realAgy, logDirWSL string) string {
	lines := []string{
		"@echo off",
		"setlocal DisableDelayedExpansion",
		`call "` + realAgy + `" --log-file "` + strings.TrimRight(logDirWSL, "/") + `/%SUPERTER_PANE_ID%.log" %*`,
		"exit /b %errorlevel%",
	}
	return strings.Join(lines, "\r\n") + "\r\n"
}

// Install writes dir/agy.cmd when its content differs and returns dir.
func Install(dir, realAgy, logDirWSL string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(dir, "agy.cmd")
	want := []byte(Content(realAgy, logDirWSL))
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, want) {
		return dir, nil
	}
	return dir, os.WriteFile(p, want, 0o644)
}

func LogPathWSL(logDirWSL, paneID string) string {
	return strings.TrimRight(logDirWSL, "/") + "/" + paneID + ".log"
}

func LogPathWin(dataDir, paneID string) string {
	return filepath.Join(dataDir, "panes", paneID+".log")
}
