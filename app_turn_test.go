package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTurnSignal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	for _, tc := range []struct{ line, want string }{
		{`{"type":"USER_INPUT"}`, "working"},
		{`{"type":"PLANNER_RESPONSE","content":"正在处理","tool_calls":[{}]}`, "working"},
		{`{"type":"PLANNER_RESPONSE","source":"MODEL","content":"已完成"}`, "answered"},
		{`{"type":"PLANNER_RESPONSE","content":" "}`, "unknown"},
		{`{"type":"PLANNER_RESPONSE",`, "unknown"},
	} {
		data := "{\"type\":\"USER_INPUT\"}\n" + tc.line + "\r\n"
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if got := turnSignal(path, 0); got != tc.want {
			t.Fatalf("signal for %s = %s, want %s", tc.line, got, tc.want)
		}
		if got := turnSignal(path, time.Now().Add(time.Minute).UnixMilli()); got != "unknown" {
			t.Fatal("accepted stale transcript")
		}
	}
}

func TestBeforeCloseWaitsForDecision(t *testing.T) {
	app := NewApp()
	close(app.ready)
	requests := 0
	app.emitFn = func(event string, payload any) {
		if event == "app:closing" {
			requests++
		}
	}
	app.EnableCloseGuard()
	if !app.beforeClose(nil) || !app.beforeClose(nil) || requests != 1 {
		t.Fatal("expected a single outstanding close request")
	}
	app.ResolveClose(false)
	if !app.beforeClose(nil) || requests != 2 {
		t.Fatal("close guard did not rearm after cancellation")
	}
	app.closeApproved = true
	if app.beforeClose(nil) {
		t.Fatal("confirmed close was blocked")
	}
}
