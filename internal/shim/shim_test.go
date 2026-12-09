package shim

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLocateAgySkipsShimDir(t *testing.T) {
	exists := func(p string) bool { return p == `C:\s\agy.cmd` || p == `C:\real\agy.cmd` }
	got := LocateAgy(`C:\s;C:\real`, `C:\S\`, `C:\fallback\agy.cmd`, exists)
	if got != `C:\real\agy.cmd` {
		t.Fatalf("got %q", got)
	}
}

func TestLocateAgyFallback(t *testing.T) {
	got := LocateAgy(`C:\a;C:\b`, `C:\s`, `C:\fallback\agy.cmd`, func(string) bool { return false })
	if got != `C:\fallback\agy.cmd` {
		t.Fatalf("got %q", got)
	}
}

func TestContentExact(t *testing.T) {
	want := "@echo off\r\n" +
		"setlocal DisableDelayedExpansion\r\n" +
		`if defined SUPERTER_STATE_FILE >"%SUPERTER_STATE_FILE%" echo running` + "\r\n" +
		`call "C:\Users\sunyanzhao\AppData\Local\agy\launch\agy.cmd" --log-file "/mnt/c/Users/sunyanzhao/AppData/Local/superTer/panes/%SUPERTER_PANE_ID%.log" %*` + "\r\n" +
		`set "EC=%errorlevel%"` + "\r\n" +
		`if defined SUPERTER_STATE_FILE >"%SUPERTER_STATE_FILE%" echo exited` + "\r\n" +
		"exit /b %EC%\r\n"
	got := Content(`C:\Users\sunyanzhao\AppData\Local\agy\launch\agy.cmd`, "/mnt/c/Users/sunyanzhao/AppData/Local/superTer/panes")
	if got != want {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestInstallIdempotent(t *testing.T) {
	dir := t.TempDir()
	if _, err := Install(dir, `C:\real\agy.cmd`, "/mnt/c/x"); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "agy.cmd")
	old := time.Now().Add(-time.Hour)
	os.Chtimes(p, old, old)
	if _, err := Install(dir, `C:\real\agy.cmd`, "/mnt/c/x"); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(p)
	if !st.ModTime().Equal(old) {
		t.Fatal("file rewritten")
	}
}

func TestLogPaths(t *testing.T) {
	if got := LogPathWSL("/mnt/c/x/panes", "p1"); got != "/mnt/c/x/panes/p1.log" {
		t.Fatal(got)
	}
	if got := LogPathWin(`C:\x`, "p1"); got != filepath.Join(`C:\x`, "panes", "p1.log") {
		t.Fatal(got)
	}
	if got := StatePathWin(`C:\x`, "p1"); got != filepath.Join(`C:\x`, "panes", "p1.state") {
		t.Fatal(got)
	}
}

func TestReadState(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "p1.state")
	if got := ReadState(p); got != "" {
		t.Fatalf("missing file got %q, want empty", got)
	}
	if err := os.WriteFile(p, []byte("  RUNNING \r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ReadState(p); got != "running" {
		t.Fatalf("got %q, want running", got)
	}
	if err := os.WriteFile(p, []byte("exited\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ReadState(p); got != "exited" {
		t.Fatalf("got %q, want exited", got)
	}
}
