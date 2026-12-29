package convlog

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const idA = "9c1cb561-50e4-41a9-a3ce-65b9f62c28e3"
const idB = "7d3221bf-a876-4ca4-bfc3-9f3b0c4393ae"

func TestTrackerCreated(t *testing.T) {
	var tr Tracker
	id, ch := tr.Feed([]byte("I1201 21:17:39.956008 1563 server.go:1255] Created conversation " + idA + " (backend=X)\n"))
	if !ch || id != idA {
		t.Fatalf("%q %v", id, ch)
	}
}

func TestTrackerRepeatNoChange(t *testing.T) {
	var tr Tracker
	tr.Feed([]byte("Created conversation " + idA + "\n"))
	if _, ch := tr.Feed([]byte("conversation_manager.go:1283] Streaming conversation " + idA + "\n")); ch {
		t.Fatal("changed on same id")
	}
}

func TestTrackerSwitch(t *testing.T) {
	var tr Tracker
	tr.Feed([]byte("Created conversation " + idA + "\n"))
	id, ch := tr.Feed([]byte("Created conversation " + idB + "\n"))
	if !ch || id != idB || tr.Current() != idB {
		t.Fatalf("%q %v", id, ch)
	}
}

func TestTrackerSplitLine(t *testing.T) {
	var tr Tracker
	if _, ch := tr.Feed([]byte("... Created conversation 9c1cb561-50e4-41a9")); ch {
		t.Fatal("changed on partial line")
	}
	id, ch := tr.Feed([]byte("-a3ce-65b9f62c28e3 (backend=X)\n"))
	if !ch || id != idA {
		t.Fatalf("%q %v", id, ch)
	}
}

func waitID(t *testing.T, c <-chan string, want string) {
	select {
	case got := <-c:
		if got != want {
			t.Fatalf("got %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout")
	}
}

func TestFollowPicksUpAppends(t *testing.T) {
	p := filepath.Join(t.TempDir(), "p.log")
	os.WriteFile(p, []byte("start\n"), 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := make(chan string, 4)
	go Follow(ctx, p, func(id string) { c <- id })
	time.Sleep(100 * time.Millisecond)
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("Created conversation " + idA + "\n")
	f.Close()
	waitID(t, c, idA)
}

func TestFollowFileAppearsLater(t *testing.T) {
	p := filepath.Join(t.TempDir(), "p.log")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := make(chan string, 4)
	go Follow(ctx, p, func(id string) { c <- id })
	time.Sleep(600 * time.Millisecond)
	os.WriteFile(p, []byte("Created conversation "+idB+"\n"), 0o644)
	waitID(t, c, idB)
}

func TestFollowDetectsRewrite(t *testing.T) {
	p := filepath.Join(t.TempDir(), "p.log")
	os.WriteFile(p, []byte("run1 header\nCreated conversation "+idA+"\n"), 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := make(chan string, 4)
	go Follow(ctx, p, func(id string) { c <- id })
	waitID(t, c, idA)
	// agy restarted with the same --log-file and truncated it; new content is longer than the old offset.
	os.WriteFile(p, []byte("run2 header with a much longer first line...........................\nCreated conversation "+idB+"\n"), 0o644)
	waitID(t, c, idB)
}

func TestFromHistoryJSONL(t *testing.T) {
	p := filepath.Join(t.TempDir(), "history.jsonl")
	base := time.Date(2026, 12, 1, 21, 0, 0, 0, time.UTC)
	ms := func(d time.Duration) string { return itoa(base.Add(d).UnixMilli()) }
	lines := `{"display":"x","timestamp":` + ms(time.Minute) + `,"workspace":"/mnt/d/other","conversationId":"other"}` + "\n" +
		`{"display":"x","timestamp":` + ms(-time.Hour) + `,"workspace":"/mnt/d/p","conversationId":"old"}` + "\n" +
		`not json` + "\n" +
		`{"display":"x","timestamp":` + ms(2*time.Minute) + `,"workspace":"/mnt/d/p","conversationId":"match"}` + "\n"
	os.WriteFile(p, []byte(lines), 0o644)
	id, ok := FromHistoryJSONL(p, "/mnt/d/p", base, base.Add(10*time.Minute))
	if !ok || id != "match" {
		t.Fatalf("%q %v", id, ok)
	}
}

func TestFromHistoryJSONLMatchWindowsCaseInsensitive(t *testing.T) {
	p := filepath.Join(t.TempDir(), "history.jsonl")
	base := time.Date(2026, 12, 11, 13, 0, 0, 0, time.UTC)
	ms := func(d time.Duration) string { return itoa(base.Add(d).UnixMilli()) }
	lines := `{"display":"hi","timestamp":` + ms(time.Minute) + `,"workspace":"D:\\我的 项目\\Space Test","conversationId":"win-conv-1"}` + "\n" +
		`{"display":"hi2","timestamp":` + ms(2*time.Minute) + `,"workspace":"d:/我的 项目/space test/","conversationId":"win-conv-2"}` + "\n"
	if err := os.WriteFile(p, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	id, ok := FromHistoryJSONLMatch(p, `D:\我的 项目\space test`, true, base, base.Add(10*time.Minute))
	if !ok || id != "win-conv-2" {
		t.Fatalf("got (%q, %v), want (win-conv-2, true)", id, ok)
	}
}
