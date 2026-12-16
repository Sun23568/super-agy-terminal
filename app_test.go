package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"superter/internal/filelink"
	"superter/internal/gitinfo"
	"superter/internal/history"
	"superter/internal/pane"
	"superter/internal/psguard"
	"superter/internal/pty"
	"superter/internal/state"
	"superter/internal/usage"
)

func newReadyApp(t *testing.T, st state.State, hist *history.Store) (*App, string) {
	t.Helper()
	ready := make(chan struct{})
	close(ready)
	statePath := filepath.Join(t.TempDir(), "state.json")
	return &App{
		ready:     ready,
		statePath: statePath,
		st:        st,
		hist:      hist,
	}, statePath
}

type fakeAppSession struct {
	exitCh chan struct{}
	once   sync.Once
}

func newFakeAppSession() *fakeAppSession {
	return &fakeAppSession{exitCh: make(chan struct{})}
}

func (s *fakeAppSession) Read([]byte) (int, error) {
	<-s.exitCh
	return 0, io.EOF
}
func (s *fakeAppSession) Write(p []byte) (int, error) { return len(p), nil }
func (s *fakeAppSession) Resize(int, int) error       { return nil }
func (s *fakeAppSession) PID() int                    { return 1 }
func (s *fakeAppSession) Wait() (int, error) {
	<-s.exitCh
	return 0, nil
}
func (s *fakeAppSession) Close() error {
	s.once.Do(func() { close(s.exitCh) })
	return nil
}

func TestValidateDir(t *testing.T) {
	app, _ := newReadyApp(t, state.State{}, nil)
	tmp := t.TempDir()

	validDir := filepath.Join(tmp, "workspace")
	if err := os.Mkdir(validDir, 0o755); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(tmp, "note.txt")
	if err := os.WriteFile(filePath, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	missingPath := filepath.Join(tmp, "missing")

	for _, raw := range []string{"", "   \t\n ", `""`, `  "  "  `} {
		if got, err := app.ValidateDir(raw); err == nil || got != "" {
			t.Errorf("ValidateDir(%q) = (%q, %v), want empty path and error", raw, got, err)
		}
	}

	if got, err := app.ValidateDir(missingPath); err == nil || got != "" {
		t.Fatalf("ValidateDir(missing) = (%q, %v), want error", got, err)
	}

	if got, err := app.ValidateDir(filePath); err == nil || got != "" {
		t.Fatalf("ValidateDir(file) = (%q, %v), want error", got, err)
	}

	padded := `  "` + validDir + `/"  `
	got, err := app.ValidateDir(padded)
	if err != nil {
		t.Fatalf("ValidateDir(%q) unexpected error: %v", padded, err)
	}
	if got != validDir {
		t.Fatalf("ValidateDir(%q) = %q, want %q", padded, got, validDir)
	}
}

func TestSeedRecentDirsFromLegacyStateAndHistory(t *testing.T) {
	tmp := t.TempDir()
	dirA := filepath.Join(tmp, "dirA")
	dirB := filepath.Join(tmp, "dirB")
	dirC := filepath.Join(tmp, "dirC")

	hist, err := history.Open(filepath.Join(tmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	if err := hist.Upsert(history.Record{
		Key:      "c-a",
		ConvID:   "c-a",
		Dir:      dirA + "/",
		ClosedAt: base.Add(3 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if err := hist.Upsert(history.Record{
		Key:      "c-b",
		ConvID:   "c-b",
		Dir:      dirB,
		ClosedAt: base.Add(2 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if err := hist.Upsert(history.Record{
		Key:      "c-c",
		ConvID:   "c-c",
		Dir:      dirC,
		ClosedAt: base.Add(1 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	app, statePath := newReadyApp(t, state.State{LastDir: dirA}, hist)

	app.seedRecentDirs()

	want := []string{dirA, dirB, dirC}
	if got := app.ListRecentDirs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("ListRecentDirs() = %#v, want %#v", got, want)
	}
	if !app.st.SeededFromHistory {
		t.Fatal("SeededFromHistory = false, want true")
	}

	saved := state.Load(statePath)
	if !saved.SeededFromHistory || saved.LastDir != dirA || !reflect.DeepEqual(saved.RecentDirs, want) {
		t.Fatalf("persisted state = %#v, want SeededFromHistory=true LastDir=%q RecentDirs=%#v", saved, dirA, want)
	}

	if err := app.RemoveRecentDir(dirB); err != nil {
		t.Fatalf("RemoveRecentDir(%q) error: %v", dirB, err)
	}

	// Re-running seedRecentDirs must keep dirB removed.
	app.seedRecentDirs()

	wantAfterRemove := []string{dirA, dirC}
	if got := app.ListRecentDirs(); !reflect.DeepEqual(got, wantAfterRemove) {
		t.Fatalf("ListRecentDirs() after re-seed = %#v, want %#v", got, wantAfterRemove)
	}
	if savedAfter := state.Load(statePath); !reflect.DeepEqual(savedAfter.RecentDirs, wantAfterRemove) {
		t.Fatalf("persisted RecentDirs after re-seed = %#v, want %#v", savedAfter.RecentDirs, wantAfterRemove)
	}
}

func TestListAndRemoveRecentDirs(t *testing.T) {
	app, statePath := newReadyApp(t, state.State{}, nil)
	tmp := t.TempDir()
	dirA := filepath.Join(tmp, "alpha")
	dirB := filepath.Join(tmp, "beta")

	initial := app.ListRecentDirs()
	if initial == nil || len(initial) != 0 {
		t.Fatalf("initial ListRecentDirs() = %#v, want non-nil empty slice", initial)
	}

	app.recordDir(dirA)
	app.recordDir(dirB)

	got := app.ListRecentDirs()
	want := []string{dirB, dirA}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ListRecentDirs() = %#v, want %#v", got, want)
	}

	// Mutating the returned slice must leave internal state unchanged.
	got[0] = "mutated"
	if gotAgain := app.ListRecentDirs(); !reflect.DeepEqual(gotAgain, want) {
		t.Fatalf("internal RecentDirs mutated: got %#v, want %#v", gotAgain, want)
	}

	if err := app.RemoveRecentDir(dirB); err != nil {
		t.Fatalf("RemoveRecentDir(%q) error: %v", dirB, err)
	}
	wantAfter := []string{dirA}
	if gotAfter := app.ListRecentDirs(); !reflect.DeepEqual(gotAfter, wantAfter) {
		t.Fatalf("ListRecentDirs() after remove = %#v, want %#v", gotAfter, wantAfter)
	}
	saved := state.Load(statePath)
	if !reflect.DeepEqual(saved.RecentDirs, wantAfter) {
		t.Fatalf("persisted RecentDirs = %#v, want %#v", saved.RecentDirs, wantAfter)
	}

	if err := app.RemoveRecentDir(filepath.Join(tmp, "nonexistent")); err != nil {
		t.Fatalf("RemoveRecentDir(nonexistent) error: %v", err)
	}
}

func TestCreatePaneAndRestoreFromHistoryRecordRecentDirs(t *testing.T) {
	tmp := t.TempDir()
	dirA := filepath.Join(tmp, "projA")
	dirB := filepath.Join(tmp, "projB")
	if err := os.MkdirAll(dirA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirB, 0o755); err != nil {
		t.Fatal(err)
	}

	hist, err := history.Open(filepath.Join(tmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := hist.Upsert(history.Record{
		Key:    "conv-b",
		ConvID: "conv-b",
		Name:   "projB",
		Dir:    dirB,
	}); err != nil {
		t.Fatal(err)
	}

	mgr := pane.New(pane.Deps{
		Start: func(pty.Options) (pty.Session, error) {
			return newFakeAppSession(), nil
		},
		History: hist,
		Follow: func(ctx context.Context, _ string, _ func(string)) {
			<-ctx.Done()
		},
		CmdExe:    "cmd.exe",
		DataDir:   tmp,
		CtrlCWait: time.Millisecond,
	})
	t.Cleanup(func() { mgr.CloseAll() })

	app, statePath := newReadyApp(t, state.State{}, hist)
	app.mgr = mgr

	if _, err := app.CreatePane(dirA, string(pane.ModePlain), 80, 24); err != nil {
		t.Fatalf("CreatePane error: %v", err)
	}
	if got := app.ListRecentDirs(); !reflect.DeepEqual(got, []string{dirA}) {
		t.Fatalf("after CreatePane ListRecentDirs() = %#v, want [%q]", got, dirA)
	}
	if saved := state.Load(statePath); saved.LastDir != dirA || !reflect.DeepEqual(saved.RecentDirs, []string{dirA}) {
		t.Fatalf("after CreatePane saved = %#v", saved)
	}

	res, err := app.RestoreFromHistory("conv-b", 80, 24)
	if err != nil || res.FocusExisting {
		t.Fatalf("first RestoreFromHistory = (%+v, %v), want fresh restore", res, err)
	}
	if got := app.ListRecentDirs(); !reflect.DeepEqual(got, []string{dirB, dirA}) {
		t.Fatalf("after RestoreFromHistory ListRecentDirs() = %#v, want [%q, %q]", got, dirB, dirA)
	}

	if _, err := app.CreatePane(dirA, string(pane.ModePlain), 80, 24); err != nil {
		t.Fatalf("second CreatePane error: %v", err)
	}
	if got := app.ListRecentDirs(); !reflect.DeepEqual(got, []string{dirA, dirB}) {
		t.Fatalf("after second CreatePane ListRecentDirs() = %#v, want [%q, %q]", got, dirA, dirB)
	}

	// Restoring an already-open conversation focuses it and leaves recent dir order unchanged.
	resFocus, err := app.RestoreFromHistory("conv-b", 80, 24)
	if err != nil || !resFocus.FocusExisting {
		t.Fatalf("second RestoreFromHistory = (%+v, %v), want FocusExisting=true", resFocus, err)
	}
	if got := app.ListRecentDirs(); !reflect.DeepEqual(got, []string{dirA, dirB}) {
		t.Fatalf("after focused RestoreFromHistory ListRecentDirs() = %#v, want [%q, %q]", got, dirA, dirB)
	}
}

func TestListSnippetsSeedsOnce(t *testing.T) {
	app, statePath := newReadyApp(t, state.State{}, nil)

	got := app.ListSnippets()
	if !reflect.DeepEqual(got, state.DefaultSnippets) {
		t.Fatalf("first ListSnippets() = %#v, want %#v", got, state.DefaultSnippets)
	}
	if len(got) != 3 {
		t.Fatalf("len(ListSnippets()) = %d, want 3", len(got))
	}

	saved := state.Load(statePath)
	if !saved.SnippetsSeeded || !reflect.DeepEqual(saved.Snippets, state.DefaultSnippets) {
		t.Fatalf("persisted state after seed = %#v, want SnippetsSeeded=true Snippets=%#v", saved, state.DefaultSnippets)
	}

	// Mutating returned slice must not affect internal state or DefaultSnippets.
	got[0].Title = "mutated"
	if again := app.ListSnippets(); !reflect.DeepEqual(again, state.DefaultSnippets) {
		t.Fatalf("ListSnippets() after caller mutation = %#v, want %#v", again, state.DefaultSnippets)
	}

	if err := app.SaveSnippets([]state.Snippet{}); err != nil {
		t.Fatalf("SaveSnippets([]) error: %v", err)
	}

	after := app.ListSnippets()
	if after == nil || len(after) != 0 {
		t.Fatalf("ListSnippets() after SaveSnippets([]) = %#v, want non-nil empty slice", after)
	}

	// Reloading from disk must preserve SnippetsSeeded=true and not re-seed defaults.
	reloadedApp, _ := newReadyApp(t, state.Load(statePath), nil)
	reloaded := reloadedApp.ListSnippets()
	if reloaded == nil || len(reloaded) != 0 {
		t.Fatalf("reloaded ListSnippets() = %#v, want non-nil empty slice", reloaded)
	}
}

func TestSaveSnippetsPersists(t *testing.T) {
	app, statePath := newReadyApp(t, state.State{}, nil)

	input := []state.Snippet{
		{Title: "", Text: ""},
		{Title: "build", Text: "go test ./..."},
		{Title: "  ", Text: "\t\n"},
		{Title: "title-only", Text: ""},
		{Title: "", Text: "text-only"},
	}
	if err := app.SaveSnippets(input); err != nil {
		t.Fatalf("SaveSnippets() error: %v", err)
	}

	want := []state.Snippet{
		{Title: "build", Text: "go test ./..."},
		{Title: "title-only", Text: ""},
		{Title: "", Text: "text-only"},
	}
	if got := app.ListSnippets(); !reflect.DeepEqual(got, want) {
		t.Fatalf("ListSnippets() = %#v, want %#v", got, want)
	}

	saved := state.Load(statePath)
	if !reflect.DeepEqual(saved.Snippets, want) {
		t.Fatalf("state.Load().Snippets = %#v, want %#v", saved.Snippets, want)
	}
}

type emittedEvent struct {
	name    string
	payload map[string]string
}

func toStringPayload(payload any) map[string]string {
	if m, ok := payload.(map[string]string); ok {
		return m
	}
	if m, ok := payload.(map[string]any); ok {
		out := make(map[string]string, 2)
		if id, ok := m["id"].(string); ok {
			out["id"] = id
		}
		if branch, ok := m["branch"].(string); ok {
			out["branch"] = branch
		}
		return out
	}
	return nil
}

func newTestPaneManager(t *testing.T) *pane.Manager {
	t.Helper()
	tmp := t.TempDir()
	hist, err := history.Open(filepath.Join(tmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	mgr := pane.New(pane.Deps{
		Start: func(pty.Options) (pty.Session, error) {
			return newFakeAppSession(), nil
		},
		History: hist,
		Follow: func(ctx context.Context, _ string, _ func(string)) {
			<-ctx.Done()
		},
		CmdExe:    "cmd.exe",
		DataDir:   tmp,
		CtrlCWait: time.Millisecond,
	})
	t.Cleanup(func() { mgr.CloseAll() })
	return mgr
}

func TestRefreshGitCachesGitDirAndEmitsOnlyOnChange(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	gitDir := filepath.Join(repo, ".git")
	subDir := filepath.Join(repo, "cmd", "app")
	nonRepo := filepath.Join(tmp, "plain")
	for _, d := range []string{gitDir, subDir, nonRepo} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	headFile := filepath.Join(gitDir, "HEAD")
	if err := os.WriteFile(headFile, []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := newTestPaneManager(t)
	repoPane, err := mgr.Create(subDir, pane.ModePlain, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	plainPane, err := mgr.Create(nonRepo, pane.ModePlain, 80, 24)
	if err != nil {
		t.Fatal(err)
	}

	app, _ := newReadyApp(t, state.State{}, nil)
	app.mgr = mgr

	// Guard check: RefreshGit without emitFn or Wails ctx must not panic.
	appNoEmit, _ := newReadyApp(t, state.State{}, nil)
	appNoEmit.mgr = mgr
	appNoEmit.RefreshGit(repoPane.ID)

	var mu sync.Mutex
	var events []emittedEvent
	findCalls := map[string]int{}

	app.emitFn = func(name string, payload any) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, emittedEvent{name: name, payload: toStringPayload(payload)})
	}
	app.findGitDirFn = func(dir string) (string, error) {
		mu.Lock()
		findCalls[dir]++
		mu.Unlock()
		return gitinfo.FindGitDir(dir)
	}

	// Non-repo initial refresh stays "" -> no event emitted.
	app.RefreshGit(plainPane.ID)
	if len(events) != 0 {
		t.Fatalf("after non-repo RefreshGit events = %#v, want empty", events)
	}

	// First repo refresh emits "main" and resolves gitDir once.
	app.RefreshGit(repoPane.ID)
	want := []emittedEvent{{name: "pane:git", payload: map[string]string{"id": repoPane.ID, "branch": "main"}}}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("after first RefreshGit events = %#v, want %#v", events, want)
	}
	if findCalls[subDir] != 1 {
		t.Fatalf("findCalls[%q] = %d, want 1", subDir, findCalls[subDir])
	}

	// Second refresh with unchanged HEAD emits nothing and reuses cached gitDir.
	app.RefreshGit(repoPane.ID)
	if len(events) != 1 {
		t.Fatalf("after unchanged RefreshGit events = %#v, want 1 event", events)
	}
	if findCalls[subDir] != 1 {
		t.Fatalf("findCalls[%q] after cached refresh = %d, want 1", subDir, findCalls[subDir])
	}

	// Switching branch emits new branch while still reusing cached gitDir.
	if err := os.WriteFile(headFile, []byte("ref: refs/heads/feat/git-bar\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.RefreshGit(repoPane.ID)
	if len(events) != 2 || events[1].payload["branch"] != "feat/git-bar" {
		t.Fatalf("after branch switch events = %#v", events)
	}
	if findCalls[subDir] != 1 {
		t.Fatalf("findCalls[%q] after branch switch = %d, want 1", subDir, findCalls[subDir])
	}

	// Removing .git transitions branch to "" and emits clearing event.
	if err := os.RemoveAll(gitDir); err != nil {
		t.Fatal(err)
	}
	app.RefreshGit(repoPane.ID)
	if len(events) != 3 || events[2].payload["branch"] != "" {
		t.Fatalf("after .git removal events = %#v, want branch=\"\"", events)
	}
}

func TestPollGitSkipsUNCDirsAndEvictsClosedPanes(t *testing.T) {
	mgr := newTestPaneManager(t)
	localDir := filepath.Join(t.TempDir(), "local")
	uncDir := `\\wsl.localhost\AgentDeck\home\agentdeck\repo`

	localPane, err := mgr.Create(localDir, pane.ModePlain, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	uncPane, err := mgr.Create(uncDir, pane.ModePlain, 80, 24)
	if err != nil {
		t.Fatal(err)
	}

	app, _ := newReadyApp(t, state.State{}, nil)
	app.mgr = mgr

	var mu sync.Mutex
	queried := map[string]int{}
	var events []emittedEvent

	app.findGitDirFn = func(dir string) (string, error) {
		mu.Lock()
		queried[dir]++
		mu.Unlock()
		return dir + "/.git", nil
	}
	app.readBranchFn = func(gd string) (string, error) {
		if gd == uncDir+"/.git" {
			return "unc-main", nil
		}
		return "local-main", nil
	}
	app.emitFn = func(name string, payload any) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, emittedEvent{name: name, payload: toStringPayload(payload)})
	}

	app.pollGitOnce()

	if queried[uncDir] != 0 {
		t.Fatalf("pollGitOnce queried UNC dir %d times, want 0", queried[uncDir])
	}
	if queried[localDir] != 1 {
		t.Fatalf("pollGitOnce queried localDir %d times, want 1", queried[localDir])
	}
	wantPoll := []emittedEvent{{name: "pane:git", payload: map[string]string{"id": localPane.ID, "branch": "local-main"}}}
	if !reflect.DeepEqual(events, wantPoll) {
		t.Fatalf("after pollGitOnce events = %#v, want %#v", events, wantPoll)
	}

	// Explicit RefreshGit (on focus/create) still reads UNC directories.
	app.RefreshGit(uncPane.ID)
	if queried[uncDir] != 1 {
		t.Fatalf("RefreshGit(unc) queried UNC dir %d times, want 1", queried[uncDir])
	}
	if len(events) != 2 || events[1].payload["id"] != uncPane.ID || events[1].payload["branch"] != "unc-main" {
		t.Fatalf("after RefreshGit(unc) events = %#v", events)
	}

	// Closing localPane and polling evicts localPane from gitCache.
	if err := mgr.Close(localPane.ID); err != nil {
		t.Fatal(err)
	}
	app.pollGitOnce()

	app.gitMu.Lock()
	_, stillCached := app.gitCache[localPane.ID]
	app.gitMu.Unlock()
	if stillCached {
		t.Fatalf("closed pane %q still in gitCache", localPane.ID)
	}
}

func TestRefreshGitAbandonsSlowReadOverTimeout(t *testing.T) {
	mgr := newTestPaneManager(t)
	dir := filepath.Join(t.TempDir(), "slow-repo")
	p, err := mgr.Create(dir, pane.ModePlain, 80, 24)
	if err != nil {
		t.Fatal(err)
	}

	app, _ := newReadyApp(t, state.State{}, nil)
	app.mgr = mgr
	app.gitTimeout = 25 * time.Millisecond

	var mu sync.Mutex
	var events []emittedEvent
	app.emitFn = func(name string, payload any) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, emittedEvent{name: name, payload: toStringPayload(payload)})
	}
	app.findGitDirFn = func(d string) (string, error) { return d + "/.git", nil }
	app.readBranchFn = func(string) (string, error) { return "main", nil }

	app.RefreshGit(p.ID)
	if len(events) != 1 || events[0].payload["branch"] != "main" {
		t.Fatalf("initial events = %#v, want main", events)
	}

	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	app.readBranchFn = func(string) (string, error) {
		<-block
		return "never-seen", nil
	}

	start := time.Now()
	app.RefreshGit(p.ID)
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Fatalf("slow RefreshGit took %v, want abandoned near 25ms", elapsed)
	}
	if len(events) != 1 {
		t.Fatalf("events after timeout = %#v, want unchanged (len 1)", events)
	}

	// Restoring fast reader returning "main" confirms cached branch "main" was preserved across timeout.
	app.readBranchFn = func(string) (string, error) { return "main", nil }
	app.RefreshGit(p.ID)
	if len(events) != 1 {
		t.Fatalf("events after restoring main = %#v, want no duplicate event", events)
	}
}

func TestRefreshGitDeliversBranchAfterEarlyPollBeforeViewMount(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	gitDir := filepath.Join(repo, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := newTestPaneManager(t)
	p, err := mgr.Create(repo, pane.ModePlain, 80, 24)
	if err != nil {
		t.Fatal(err)
	}

	app, _ := newReadyApp(t, state.State{}, nil)
	app.mgr = mgr

	var mu sync.Mutex
	var events []emittedEvent
	app.emitFn = func(name string, payload any) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, emittedEvent{name: name, payload: toStringPayload(payload)})
	}

	// Simulate 5s poller running after mgr.Create added the pane, before frontend addView mounted views.get(id).
	app.pollGitOnce()
	if len(events) != 1 || events[0].payload["branch"] != "main" {
		t.Fatalf("after early pollGitOnce events = %#v, want 1 main event", events)
	}

	// Frontend discards that early event (views.get(id) absent), mounts the view, and calls RefreshGit(id).
	// RefreshGit must still deliver "main" once for this newly mounted pane.
	app.RefreshGit(p.ID)
	if len(events) != 2 || events[1].payload["id"] != p.ID || events[1].payload["branch"] != "main" {
		t.Fatalf("after first explicit RefreshGit events = %#v, want second main event delivered to mounted view", events)
	}

	// Subsequent explicit RefreshGit and background polls with unchanged branch must stay silent.
	app.RefreshGit(p.ID)
	app.pollGitOnce()
	if len(events) != 2 {
		t.Fatalf("after subsequent unchanged refreshes events = %#v, want len 2", events)
	}
}

func TestResolvePathsRealFilesDirsAndUnknownPane(t *testing.T) {
	tmp := t.TempDir()
	subDir := filepath.Join(tmp, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	existingFile := filepath.Join(subDir, "a.go")
	if err := os.WriteFile(existingFile, []byte("package sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	spacedFile := filepath.Join(subDir, "a b.md")
	if err := os.WriteFile(spacedFile, []byte("# doc\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	app, _ := newReadyApp(t, state.State{}, nil)
	app.paneDirFn = func(id string) (string, bool) {
		if id == "p1" {
			return tmp, true
		}
		return "", false
	}

	wantFile, ok := filelink.ToWindows(tmp, "sub/a.go")
	if !ok {
		t.Fatal("ToWindows(tmp, sub/a.go) failed")
	}
	wantDir, ok := filelink.ToWindows(tmp, "sub")
	if !ok {
		t.Fatal("ToWindows(tmp, sub) failed")
	}
	wantSpaced, ok := filelink.ToWindows(tmp, "sub/a b.md")
	if !ok {
		t.Fatal("ToWindows(tmp, sub/a b.md) failed")
	}

	fileURL := "file://" + strings.ReplaceAll(filepath.ToSlash(spacedFile), " ", "%20")
	candidates := []string{
		"sub/a.go",
		"sub",
		"sub/missing.go",
		fileURL,
		"https://example.com/a.go",
	}
	got := app.ResolvePaths("p1", candidates)
	want := []string{
		wantFile,
		wantDir,
		"",
		wantSpaced,
		"",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ResolvePaths(p1) = %#v, want %#v", got, want)
	}

	// Unknown paneID returns all "" with matching length.
	gotUnknown := app.ResolvePaths("unknown", candidates)
	wantUnknown := make([]string, len(candidates))
	if !reflect.DeepEqual(gotUnknown, wantUnknown) {
		t.Fatalf("ResolvePaths(unknown) = %#v, want %#v", gotUnknown, wantUnknown)
	}

	// Empty candidate slice returns non-nil empty slice.
	gotEmpty := app.ResolvePaths("p1", nil)
	if gotEmpty == nil || len(gotEmpty) != 0 {
		t.Fatalf("ResolvePaths(nil) = %#v, want non-nil empty slice", gotEmpty)
	}

	// Also verify default pane.Manager lookup and Windows drive translation (D:\... -> /mnt/d/...).
	mgr := newTestPaneManager(t)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create(wd, pane.ModePlain, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	appMgr, _ := newReadyApp(t, state.State{}, nil)
	appMgr.mgr = mgr
	wantAppGo, ok := filelink.ToWindows(wd, "app.go")
	if !ok {
		t.Fatal("ToWindows(wd, app.go) failed")
	}
	gotMgr := appMgr.ResolvePaths(p.ID, []string{"app.go", "nonexistent_12345.go"})
	wantMgr := []string{wantAppGo, ""}
	if !reflect.DeepEqual(gotMgr, wantMgr) {
		t.Fatalf("ResolvePaths via mgr = %#v, want %#v", gotMgr, wantMgr)
	}
}

func TestResolvePathsCachesFor30sPerPane(t *testing.T) {
	tmp := t.TempDir()
	target := filepath.Join(tmp, "cached.go")
	if err := os.WriteFile(target, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	statCalls := 0

	app, _ := newReadyApp(t, state.State{}, nil)
	app.paneDirFn = func(id string) (string, bool) {
		if id == "p1" || id == "p2" {
			return tmp, true
		}
		return "", false
	}
	app.nowFn = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	app.statFn = func(winPath string) (os.FileInfo, error) {
		mu.Lock()
		statCalls++
		mu.Unlock()
		return statWinPath(winPath)
	}

	wantWin, _ := filelink.ToWindows(tmp, "cached.go")

	// Initial resolve stats once.
	if got := app.ResolvePaths("p1", []string{"cached.go"}); !reflect.DeepEqual(got, []string{wantWin}) {
		t.Fatalf("initial ResolvePaths = %#v, want [%q]", got, wantWin)
	}
	if statCalls != 1 {
		t.Fatalf("statCalls = %d, want 1", statCalls)
	}

	// Within 30s (at +29s), equivalent candidate "./cached.go" on same pane hits cache even after file removal.
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	now = now.Add(29 * time.Second)
	mu.Unlock()

	if got := app.ResolvePaths("p1", []string{"./cached.go"}); !reflect.DeepEqual(got, []string{wantWin}) {
		t.Fatalf("cached ResolvePaths at +29s = %#v, want [%q]", got, wantWin)
	}
	if statCalls != 1 {
		t.Fatalf("statCalls at +29s = %d, want 1", statCalls)
	}

	// Different pane p2 does not share p1's cache entry and observes the removed file.
	if got := app.ResolvePaths("p2", []string{"cached.go"}); !reflect.DeepEqual(got, []string{""}) {
		t.Fatalf("ResolvePaths(p2) = %#v, want [\"\"]", got)
	}
	if statCalls != 2 {
		t.Fatalf("statCalls after p2 = %d, want 2", statCalls)
	}

	// At +30s from initial p1 stat, p1's cache entry expires and re-stats, seeing the file is gone.
	mu.Lock()
	now = now.Add(1 * time.Second)
	mu.Unlock()

	if got := app.ResolvePaths("p1", []string{"cached.go"}); !reflect.DeepEqual(got, []string{""}) {
		t.Fatalf("ResolvePaths(p1) after 30s expiry = %#v, want [\"\"]", got)
	}
	if statCalls != 3 {
		t.Fatalf("statCalls after expiry = %d, want 3", statCalls)
	}
}

func TestResolvePathsStatTimeoutTreatsSlowPathAsMissing(t *testing.T) {
	tmp := t.TempDir()
	app, _ := newReadyApp(t, state.State{}, nil)
	app.paneDirFn = func(id string) (string, bool) {
		return tmp, id == "p1"
	}
	app.statTimeout = 25 * time.Millisecond

	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	app.statFn = func(string) (os.FileInfo, error) {
		<-block
		return nil, nil
	}

	start := time.Now()
	got := app.ResolvePaths("p1", []string{"slow.go"})
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Fatalf("ResolvePaths took %v, want abandoned near 25ms", elapsed)
	}
	if !reflect.DeepEqual(got, []string{""}) {
		t.Fatalf("ResolvePaths on timeout = %#v, want [\"\"]", got)
	}
}

func TestResolvePathsEvictsCacheOnPaneExit(t *testing.T) {
	tmp := t.TempDir()
	target := filepath.Join(tmp, "live.go")
	if err := os.WriteFile(target, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	app, _ := newReadyApp(t, state.State{}, nil)
	hist, err := history.Open(filepath.Join(tmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	mgr := pane.New(pane.Deps{
		Start: func(pty.Options) (pty.Session, error) {
			return newFakeAppSession(), nil
		},
		History: hist,
		Events:  emitter{app},
		Follow: func(ctx context.Context, _ string, _ func(string)) {
			<-ctx.Done()
		},
		CmdExe:    "cmd.exe",
		DataDir:   tmp,
		CtrlCWait: time.Millisecond,
	})
	t.Cleanup(func() { mgr.CloseAll() })
	app.mgr = mgr

	p, err := mgr.Create(tmp, pane.ModePlain, 80, 24)
	if err != nil {
		t.Fatal(err)
	}

	wantWin, _ := filelink.ToWindows(tmp, "live.go")
	if got := app.ResolvePaths(p.ID, []string{"live.go"}); !reflect.DeepEqual(got, []string{wantWin}) {
		t.Fatalf("ResolvePaths before close = %#v, want [%q]", got, wantWin)
	}

	app.pathMu.Lock()
	cachedBefore := len(app.pathCache)
	app.pathMu.Unlock()
	if cachedBefore == 0 {
		t.Fatal("expected pathCache to contain entry before pane exit")
	}

	if err := mgr.Close(p.ID); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		app.pathMu.Lock()
		remaining := len(app.pathCache)
		app.pathMu.Unlock()
		if remaining == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected pathCache to be evicted after pane exit, still has %d entries", remaining)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestOpenInEditorBuildsVSCodeURLAndPropagatesError(t *testing.T) {
	app, _ := newReadyApp(t, state.State{}, nil)

	// Default non-Windows openURL succeeds without error.
	if err := app.OpenInEditor(`D:\x`, 0, 0); err != nil {
		t.Fatalf("default OpenInEditor error: %v", err)
	}

	var gotURL string
	app.openURLFn = func(u string) error {
		gotURL = u
		return nil
	}
	if err := app.OpenInEditor(`D:\a b\c.go`, 12, 3); err != nil {
		t.Fatalf("OpenInEditor error: %v", err)
	}
	wantURL := "vscode://file/D:/a%20b/c.go:12:3"
	if gotURL != wantURL {
		t.Fatalf("OpenInEditor opened %q, want %q", gotURL, wantURL)
	}

	wantErr := errors.New("protocol not registered")
	app.openURLFn = func(string) error { return wantErr }
	err := app.OpenInEditor(`D:\x`, 1, 0)
	if !errors.Is(err, wantErr) {
		t.Fatalf("OpenInEditor error = %v, want %v", err, wantErr)
	}
	if err.Error() != `无法用 VS Code 打开：D:\x` {
		t.Fatalf("OpenInEditor error msg = %q, want %q", err.Error(), `无法用 VS Code 打开：D:\x`)
	}
}

func TestFileOpenConfigSeedSaveEmptyAndReset(t *testing.T) {
	app, statePath := newReadyApp(t, state.State{}, nil)

	// First call seeds defaults and persists FileOpenSeeded.
	got := app.GetFileOpenConfig()
	if got.DefaultMode != state.FileOpenVSCode || got.DirMode != state.FileOpenVSCode || len(got.Rules) == 0 {
		t.Fatalf("seeded config = %#v, want defaults", got)
	}
	saved := state.Load(statePath)
	if !saved.FileOpenSeeded {
		t.Fatal("expected FileOpenSeeded=true after GetFileOpenConfig")
	}

	// Saving empty rules persists and does NOT re-seed on subsequent GetFileOpenConfig.
	emptyRes, err := app.SaveFileOpenConfig(state.FileOpenConfig{
		DefaultMode: state.FileOpenVSCode,
		DirMode:     state.FileOpenSystem,
		Rules:       []state.FileOpenRule{},
	})
	if err != nil {
		t.Fatalf("SaveFileOpenConfig(empty) error: %v", err)
	}
	if emptyRes.Rules == nil || len(emptyRes.Rules) != 0 || emptyRes.DirMode != state.FileOpenSystem {
		t.Fatalf("emptyRes = %#v", emptyRes)
	}
	reloaded := state.Load(statePath)
	app2, _ := newReadyApp(t, reloaded, nil)
	got2 := app2.GetFileOpenConfig()
	if got2.Rules == nil || len(got2.Rules) != 0 || got2.DirMode != state.FileOpenSystem {
		t.Fatalf("reloaded empty config = %#v, want empty rules preserved", got2)
	}

	// Rejecting protected ext as system does not overwrite persisted state.
	if _, err := app.SaveFileOpenConfig(state.FileOpenConfig{
		DefaultMode: state.FileOpenVSCode,
		DirMode:     state.FileOpenVSCode,
		Rules:       []state.FileOpenRule{{Ext: "ps1", Mode: state.FileOpenSystem}},
	}); err == nil {
		t.Fatal("expected SaveFileOpenConfig to reject ps1=system")
	}

	// Reset restores defaults.
	resetCfg, err := app.ResetFileOpenConfig()
	if err != nil {
		t.Fatalf("ResetFileOpenConfig error: %v", err)
	}
	if resetCfg.DirMode != state.FileOpenVSCode || len(resetCfg.Rules) == 0 {
		t.Fatalf("resetCfg = %#v, want defaults", resetCfg)
	}
}

func TestOpenInEditorRoutingErrorsAndStatTimeout(t *testing.T) {
	tmp := t.TempDir()
	dirWin, _ := filelink.ToWindows(tmp, ".")

	app, _ := newReadyApp(t, state.State{}, nil)
	var opened []string
	app.openURLFn = func(u string) error {
		opened = append(opened, u)
		return nil
	}

	// Default config: xlsx -> system raw path; dir -> vscode URL.
	if err := app.OpenInEditor(`D:\docs\报告.xlsx`, 0, 0); err != nil {
		t.Fatalf("open xlsx error: %v", err)
	}
	if err := app.OpenInEditor(dirWin, 0, 0); err != nil {
		t.Fatalf("open dir error: %v", err)
	}
	wantDirURL := filelink.VSCodeURL(dirWin, 0, 0)
	if !reflect.DeepEqual(opened, []string{`D:\docs\报告.xlsx`, wantDirURL}) {
		t.Fatalf("opened = %#v", opened)
	}

	// Switch dirMode=system and defaultMode=system -> dir opens raw path, exe blocked, no-assoc formatted.
	_, err := app.SaveFileOpenConfig(state.FileOpenConfig{
		DefaultMode: state.FileOpenSystem,
		DirMode:     state.FileOpenSystem,
		Rules:       []state.FileOpenRule{},
	})
	if err != nil {
		t.Fatal(err)
	}
	opened = nil
	if err := app.OpenInEditor(dirWin, 0, 0); err != nil {
		t.Fatalf("open dir system error: %v", err)
	}
	if !reflect.DeepEqual(opened, []string{dirWin}) {
		t.Fatalf("dir system opened = %#v, want [%q]", opened, dirWin)
	}

	// Executable blocked when resolved to system.
	opened = nil
	err = app.OpenInEditor(`D:\tool\installer.exe`, 0, 0)
	if !errors.Is(err, filelink.ErrBlockedExecutable) {
		t.Fatalf("exe err = %v, want ErrBlockedExecutable", err)
	}
	if err.Error() != `为防止误运行，已拦截用系统默认程序打开：D:\tool\installer.exe` {
		t.Fatalf("exe err msg = %q", err.Error())
	}
	if len(opened) != 0 {
		t.Fatalf("blocked exe should not invoke openURL, got %#v", opened)
	}

	// Generic system open failure vs SE_ERR_NOASSOC error message.
	app.openURLFn = func(string) error { return errors.New("shell failed") }
	err = app.OpenInEditor(`D:\docs\a.xlsx`, 0, 0)
	if err == nil || err.Error() != `无法用系统默认程序打开：D:\docs\a.xlsx` {
		t.Fatalf("generic system err = %v", err)
	}

	app.openURLFn = func(string) error { return fmt.Errorf("ShellExecuteW failed: %w", errNoAssociation) }
	err = app.OpenInEditor(`D:\docs\a.xlsx`, 0, 0)
	if err == nil || err.Error() != `无法用系统默认程序打开（未关联默认应用）：D:\docs\a.xlsx` {
		t.Fatalf("no-assoc err = %v", err)
	}

	// Stat timeout falls back to file routing without hanging.
	app.statTimeout = 25 * time.Millisecond
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	app.statFn = func(string) (os.FileInfo, error) {
		<-block
		return nil, nil
	}
	var lastTarget string
	app.openURLFn = func(u string) error {
		lastTarget = u
		return nil
	}
	start := time.Now()
	if err := app.OpenInEditor(`D:\slow\a.xlsx`, 0, 0); err != nil {
		t.Fatalf("open on stat timeout error: %v", err)
	}
	if time.Since(start) > 300*time.Millisecond {
		t.Fatalf("OpenInEditor hung on slow stat")
	}
	if lastTarget != `D:\slow\a.xlsx` {
		t.Fatalf("lastTarget = %q, want raw xlsx path", lastTarget)
	}
}

func setupRepoWithWorktrees(t *testing.T) (repo, mainGitDir, wtADir, wtAGitDir, wtBDir, wtBGitDir string) {
	t.Helper()
	tmp := t.TempDir()
	repo = filepath.Join(tmp, "repo")
	mainGitDir = filepath.Join(repo, ".git")
	wtADir = filepath.Join(repo, ".worktrees", "wt-a")
	wtAGitDir = filepath.Join(mainGitDir, "worktrees", "wt-a")
	wtBDir = filepath.Join(repo, ".worktrees", "wt-b")
	wtBGitDir = filepath.Join(mainGitDir, "worktrees", "wt-b")
	for _, d := range []string{mainGitDir, wtADir, wtAGitDir, wtBDir, wtBGitDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, content string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(mainGitDir, "HEAD"), "ref: refs/heads/main\n")
	write(filepath.Join(wtADir, ".git"), "gitdir: "+wtAGitDir+"\n")
	write(filepath.Join(wtAGitDir, "commondir"), "../..\n")
	write(filepath.Join(wtAGitDir, "gitdir"), filepath.Join(wtADir, ".git")+"\n")
	write(filepath.Join(wtAGitDir, "HEAD"), "ref: refs/heads/feat/a\n")
	write(filepath.Join(wtBDir, ".git"), "gitdir: "+wtBGitDir+"\n")
	write(filepath.Join(wtBGitDir, "commondir"), "../..\n")
	write(filepath.Join(wtBGitDir, "gitdir"), filepath.Join(wtBDir, ".git")+"\n")
	write(filepath.Join(wtBGitDir, "HEAD"), "ref: refs/heads/feat/b\n")
	return
}

func writeTranscriptToolCall(t *testing.T, brainRoot, convID, toolName, argKey, argVal string) {
	t.Helper()
	logDir := filepath.Join(brainRoot, convID, ".system_generated", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	escapedVal := strings.ReplaceAll(strings.ReplaceAll(argVal, `\`, `\\`), `"`, `\"`)
	line := fmt.Sprintf(`{"type":"PLANNER_RESPONSE","tool_calls":[{"name":%q,"args":{%q:"\"%s\""}}]}`+"\n", toolName, argKey, escapedVal)
	f, err := os.OpenFile(filepath.Join(logDir, "transcript.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(line); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshGit_TracksPerPaneWorktreeWithoutCrossTalkAndSkipsTranscriptWithoutWorktrees(t *testing.T) {
	// Part 1: Repo without linked worktrees must skip reading transcript.jsonl completely.
	plainTmp := t.TempDir()
	singleRepo := filepath.Join(plainTmp, "single")
	if err := os.MkdirAll(filepath.Join(singleRepo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(singleRepo, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	brainRoot := filepath.Join(plainTmp, "brain")
	writeTranscriptToolCall(t, brainRoot, "conv-single", "edit_file", "Path", filepath.Join(singleRepo, "a.go"))

	hist, err := history.Open(filepath.Join(plainTmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := hist.Upsert(history.Record{Key: "conv-single", ConvID: "conv-single", Name: "single", Dir: singleRepo}); err != nil {
		t.Fatal(err)
	}

	mgr := pane.New(pane.Deps{
		Start:     func(pty.Options) (pty.Session, error) { return newFakeAppSession(), nil },
		History:   hist,
		Follow:    func(ctx context.Context, _ string, _ func(string)) { <-ctx.Done() },
		CmdExe:    "cmd.exe",
		DataDir:   plainTmp,
		CtrlCWait: time.Millisecond,
	})
	t.Cleanup(func() { mgr.CloseAll() })

	app, _ := newReadyApp(t, state.State{}, hist)
	app.mgr = mgr
	app.brainRoot = brainRoot

	var mu sync.Mutex
	var rawEvents []map[string]any
	app.emitFn = func(name string, payload any) {
		if name != "pane:git" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if m, ok := payload.(map[string]any); ok {
			rawEvents = append(rawEvents, m)
		}
	}

	singlePane, _, err := mgr.Restore("conv-single", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	app.RefreshGit(singlePane.ID)
	app.gitMu.Lock()
	singleCache := app.gitCache[singlePane.ID]
	app.gitMu.Unlock()
	if singleCache.tracker.Offset != 0 {
		t.Fatalf("single-repo tracker.Offset = %d, want 0 (skip transcript without linked worktrees)", singleCache.tracker.Offset)
	}
	if len(rawEvents) != 1 || rawEvents[0]["branch"] != "main" || rawEvents[0]["hasWorktrees"] != false {
		t.Fatalf("single-repo events = %#v", rawEvents)
	}

	// Part 2: Two panes in the same main repo independently track different worktrees.
	repo, _, wtADir, _, wtBDir, _ := setupRepoWithWorktrees(t)
	if err := hist.Upsert(history.Record{Key: "conv-a", ConvID: "conv-a", Name: "repo-a", Dir: repo}); err != nil {
		t.Fatal(err)
	}
	if err := hist.Upsert(history.Record{Key: "conv-b", ConvID: "conv-b", Name: "repo-b", Dir: repo}); err != nil {
		t.Fatal(err)
	}
	writeTranscriptToolCall(t, brainRoot, "conv-a", "edit_file", "Path", filepath.Join(wtADir, "app.go"))
	writeTranscriptToolCall(t, brainRoot, "conv-b", "run_command", "CommandLine", "cd .worktrees/wt-b && go test ./...")

	paneA, _, err := mgr.Restore("conv-a", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	paneB, _, err := mgr.Restore("conv-b", 80, 24)
	if err != nil {
		t.Fatal(err)
	}

	rawEvents = nil
	app.RefreshGit(paneA.ID)
	app.RefreshGit(paneB.ID)
	if len(rawEvents) != 2 {
		t.Fatalf("multi-pane events = %#v, want 2", rawEvents)
	}
	if rawEvents[0]["id"] != paneA.ID || rawEvents[0]["branch"] != "feat/a" || rawEvents[0]["isWorktree"] != true || rawEvents[0]["manual"] != false || rawEvents[0]["hasWorktrees"] != true {
		t.Fatalf("paneA event = %#v", rawEvents[0])
	}
	if rawEvents[1]["id"] != paneB.ID || rawEvents[1]["branch"] != "feat/b" || rawEvents[1]["isWorktree"] != true || rawEvents[1]["manual"] != false || rawEvents[1]["hasWorktrees"] != true {
		t.Fatalf("paneB event = %#v", rawEvents[1])
	}

	// Removing wt-a falls paneA back to main without affecting paneB.
	if err := os.RemoveAll(wtADir); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(repo, ".git", "worktrees", "wt-a")); err != nil {
		t.Fatal(err)
	}
	app.RefreshGit(paneA.ID)
	app.RefreshGit(paneB.ID)
	if len(rawEvents) != 3 {
		t.Fatalf("after wt-a removal events = %#v, want 3 (only paneA changed)", rawEvents)
	}
	if rawEvents[2]["id"] != paneA.ID || rawEvents[2]["branch"] != "main" || rawEvents[2]["isWorktree"] != false {
		t.Fatalf("paneA fallback event = %#v", rawEvents[2])
	}
	_ = wtBDir
}

func TestListAndSelectGitWorktree_ManualOverrideAndAutoReset(t *testing.T) {
	repo, mainGitDir, wtADir, wtAGitDir, wtBDir, wtBGitDir := setupRepoWithWorktrees(t)
	tmp := t.TempDir()
	brainRoot := filepath.Join(tmp, "brain")
	hist, err := history.Open(filepath.Join(tmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := hist.Upsert(history.Record{Key: "conv-wt", ConvID: "conv-wt", Name: "repo", Dir: repo}); err != nil {
		t.Fatal(err)
	}
	mgr := pane.New(pane.Deps{
		Start:     func(pty.Options) (pty.Session, error) { return newFakeAppSession(), nil },
		History:   hist,
		Follow:    func(ctx context.Context, _ string, _ func(string)) { <-ctx.Done() },
		CmdExe:    "cmd.exe",
		DataDir:   tmp,
		CtrlCWait: time.Millisecond,
	})
	t.Cleanup(func() { mgr.CloseAll() })

	app, _ := newReadyApp(t, state.State{}, hist)
	app.mgr = mgr
	app.brainRoot = brainRoot

	var mu sync.Mutex
	var gitEvents []map[string]any
	app.emitFn = func(name string, payload any) {
		if name != "pane:git" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if m, ok := payload.(map[string]any); ok {
			gitEvents = append(gitEvents, m)
		}
	}

	agyPane, _, err := mgr.Restore("conv-wt", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	plainPane, err := mgr.Create(repo, pane.ModePlain, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	wtStartupPane, err := mgr.Create(wtADir, pane.ModePlain, 80, 24)
	if err != nil {
		t.Fatal(err)
	}

	agyList, err := app.ListGitWorktrees(agyPane.ID)
	if err != nil {
		t.Fatalf("ListGitWorktrees(agy) error: %v", err)
	}
	if !agyList.CanAuto || agyList.Mode != "auto" || len(agyList.Items) != 3 {
		t.Fatalf("agyList = %+v", agyList)
	}

	plainList, err := app.ListGitWorktrees(plainPane.ID)
	if err != nil {
		t.Fatalf("ListGitWorktrees(plain) error: %v", err)
	}
	if plainList.CanAuto {
		t.Fatalf("plainList.CanAuto = true, want false")
	}

	// Starting directly in a linked worktree lists main + sibling worktrees and defaults to startup worktree.
	wtList, err := app.ListGitWorktrees(wtStartupPane.ID)
	if err != nil {
		t.Fatalf("ListGitWorktrees(wtStartup) error: %v", err)
	}
	if !gitinfo.SameGitDir(wtList.StartupGitDir, wtAGitDir) || !gitinfo.SameGitDir(wtList.ActiveGitDir, wtAGitDir) || len(wtList.Items) != 3 {
		t.Fatalf("wtStartup list = %+v", wtList)
	}

	// Manual pin to wt-b overrides transcript updates.
	if err := app.SelectGitWorktree(agyPane.ID, wtBGitDir); err != nil {
		t.Fatalf("SelectGitWorktree(wt-b) error: %v", err)
	}
	if len(gitEvents) == 0 || gitEvents[len(gitEvents)-1]["branch"] != "feat/b" || gitEvents[len(gitEvents)-1]["manual"] != true {
		t.Fatalf("after manual select gitEvents = %#v", gitEvents)
	}
	writeTranscriptToolCall(t, brainRoot, "conv-wt", "edit_file", "Path", filepath.Join(wtADir, "main.go"))
	app.RefreshGit(agyPane.ID)
	if gitEvents[len(gitEvents)-1]["branch"] != "feat/b" {
		t.Fatalf("manual pin overridden by transcript: %#v", gitEvents)
	}

	// Invalid gitDir rejected.
	if err := app.SelectGitWorktree(agyPane.ID, filepath.Join(tmp, "bogus")); err == nil {
		t.Fatal("SelectGitWorktree(invalid) = nil, want error")
	}

	// Resetting to auto picks up transcript's wt-a.
	if err := app.SelectGitWorktree(agyPane.ID, ""); err != nil {
		t.Fatalf("SelectGitWorktree(auto) error: %v", err)
	}
	last := gitEvents[len(gitEvents)-1]
	if last["branch"] != "feat/a" || last["manual"] != false || last["isWorktree"] != true {
		t.Fatalf("after reset to auto last event = %#v", last)
	}

	// Manual pin to a worktree that gets deleted falls back automatically.
	if err := app.SelectGitWorktree(plainPane.ID, wtBGitDir); err != nil {
		t.Fatalf("SelectGitWorktree(plain, wt-b) error: %v", err)
	}
	if err := os.RemoveAll(wtBDir); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(wtBGitDir); err != nil {
		t.Fatal(err)
	}
	app.RefreshGit(plainPane.ID)
	last = gitEvents[len(gitEvents)-1]
	if last["id"] != plainPane.ID || last["branch"] != "main" || last["manual"] != false {
		t.Fatalf("after pinned worktree deletion last = %#v", last)
	}
	_ = mainGitDir
}

func TestRefreshGit_TransientReadFailurePreservesBranch(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	gitDir := filepath.Join(repo, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := newTestPaneManager(t)
	p, err := mgr.Create(repo, pane.ModePlain, 80, 24)
	if err != nil {
		t.Fatal(err)
	}

	app, _ := newReadyApp(t, state.State{}, nil)
	app.mgr = mgr
	app.headRetryDelay = time.Millisecond

	var mu sync.Mutex
	var branches []string
	app.emitFn = func(name string, payload any) {
		if name != "pane:git" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		branches = append(branches, toStringPayload(payload)["branch"])
	}

	// Initial read succeeds -> "main".
	app.RefreshGit(p.ID)
	if !reflect.DeepEqual(branches, []string{"main"}) {
		t.Fatalf("initial branches = %#v, want [main]", branches)
	}

	// First read fails transiently, retry succeeds with "feat/x" -> no empty flicker.
	calls := 0
	app.readBranchFn = func(string) (string, error) {
		calls++
		if calls == 1 {
			return "", errors.New("sharing violation")
		}
		return "feat/x", nil
	}
	app.RefreshGit(p.ID)
	if !reflect.DeepEqual(branches, []string{"main", "feat/x"}) {
		t.Fatalf("after transient retry branches = %#v, want [main, feat/x]", branches)
	}

	// Persistent transient failure while .git directory still exists preserves "feat/x" without clearing.
	app.readBranchFn = func(string) (string, error) {
		return "", errors.New("sharing violation")
	}
	app.RefreshGit(p.ID)
	if !reflect.DeepEqual(branches, []string{"main", "feat/x"}) {
		t.Fatalf("after persistent transient failure branches = %#v, want unchanged [main, feat/x]", branches)
	}

	// Genuine .git removal emits clearing event "".
	app.readBranchFn = nil
	if err := os.RemoveAll(gitDir); err != nil {
		t.Fatal(err)
	}
	app.RefreshGit(p.ID)
	if !reflect.DeepEqual(branches, []string{"main", "feat/x", ""}) {
		t.Fatalf("after .git removal branches = %#v, want [main, feat/x, \"\"]", branches)
	}
}

func TestEmitterConvTriggersAsyncRefreshGit(t *testing.T) {
	repo, _, wtADir, _, _, _ := setupRepoWithWorktrees(t)
	tmp := t.TempDir()
	brainRoot := filepath.Join(tmp, "brain")
	writeTranscriptToolCall(t, brainRoot, "conv-live", "edit_file", "Path", filepath.Join(wtADir, "app.go"))

	hist, err := history.Open(filepath.Join(tmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	app, _ := newReadyApp(t, state.State{}, hist)
	app.brainRoot = brainRoot

	convCh := make(chan string, 1)
	gitCh := make(chan string, 4)
	app.emitFn = func(name string, payload any) {
		switch name {
		case "pane:conv":
			if m, ok := payload.(map[string]string); ok {
				convCh <- m["convId"]
			}
		case "pane:git":
			gitCh <- toStringPayload(payload)["branch"]
		}
	}

	triggerConv := make(chan string, 1)
	mgr := pane.New(pane.Deps{
		Start:   func(pty.Options) (pty.Session, error) { return newFakeAppSession(), nil },
		History: hist,
		Events:  emitter{app},
		Follow: func(ctx context.Context, _ string, onChange func(string)) {
			select {
			case id := <-triggerConv:
				onChange(id)
			case <-ctx.Done():
			}
			<-ctx.Done()
		},
		CmdExe:    "cmd.exe",
		DataDir:   tmp,
		CtrlCWait: time.Millisecond,
	})
	t.Cleanup(func() { mgr.CloseAll() })
	app.mgr = mgr

	if _, err := mgr.Create(repo, pane.ModeAgy, 80, 24); err != nil {
		t.Fatal(err)
	}
	triggerConv <- "conv-live"

	select {
	case got := <-convCh:
		if got != "conv-live" {
			t.Fatalf("pane:conv = %q, want conv-live", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for pane:conv")
	}

	select {
	case b := <-gitCh:
		if b != "feat/a" {
			t.Fatalf("pane:git after pane:conv = %q, want feat/a", b)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for async pane:git after pane:conv")
	}
}

func TestRefreshGit_LinkedWorktreeTransientHEADPreservesManualPinAndTracking(t *testing.T) {
	repo, _, _, wtAGitDir, _, _ := setupRepoWithWorktrees(t)
	mgr := newTestPaneManager(t)
	p, err := mgr.Create(repo, pane.ModePlain, 80, 24)
	if err != nil {
		t.Fatal(err)
	}

	app, _ := newReadyApp(t, state.State{}, nil)
	app.mgr = mgr
	app.headRetryDelay = time.Millisecond

	var mu sync.Mutex
	var events []map[string]any
	app.emitFn = func(name string, payload any) {
		if name != "pane:git" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if m, ok := payload.(map[string]any); ok {
			events = append(events, m)
		}
	}

	if err := app.SelectGitWorktree(p.ID, wtAGitDir); err != nil {
		t.Fatalf("SelectGitWorktree(wt-a) error: %v", err)
	}
	if len(events) != 1 || events[0]["branch"] != "feat/a" || events[0]["manual"] != true {
		t.Fatalf("initial manual events = %#v", events)
	}

	// Simulate transient unreadable HEAD during atomic replace inside wt-a (wtAGitDir and wtADir remain).
	headPath := filepath.Join(wtAGitDir, "HEAD")
	if err := os.Remove(headPath); err != nil {
		t.Fatal(err)
	}
	app.RefreshGit(p.ID)

	if len(events) != 1 {
		t.Fatalf("transient HEAD gap emitted unexpected event: %#v", events)
	}
	app.gitMu.Lock()
	entry := app.gitCache[p.ID]
	app.gitMu.Unlock()
	if entry.mode != "manual" || !gitinfo.SameGitDir(entry.pinnedGitDir, wtAGitDir) || entry.branch != "feat/a" {
		t.Fatalf("manual pin lost across transient HEAD gap: %+v", entry)
	}
}

func TestSelectGitWorktree_NotOverwrittenByInFlightRefresh(t *testing.T) {
	repo, mainGitDir, wtADir, wtAGitDir, wtBDir, wtBGitDir := setupRepoWithWorktrees(t)
	mgr := newTestPaneManager(t)
	p, err := mgr.Create(repo, pane.ModePlain, 80, 24)
	if err != nil {
		t.Fatal(err)
	}

	app, _ := newReadyApp(t, state.State{}, nil)
	app.mgr = mgr

	var mu sync.Mutex
	var events []map[string]any
	app.emitFn = func(name string, payload any) {
		if name != "pane:git" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if m, ok := payload.(map[string]any); ok {
			events = append(events, m)
		}
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var blockMu sync.Mutex
	blocked := false
	app.listWorktreesFn = func(dir string) (string, []gitinfo.Worktree, error) {
		blockMu.Lock()
		first := !blocked
		blocked = true
		blockMu.Unlock()
		if first {
			close(entered)
			<-release
		}
		return gitinfo.ListWorktrees(dir)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		app.RefreshGit(p.ID)
	}()

	<-entered
	if err := app.SelectGitWorktree(p.ID, wtBGitDir); err != nil {
		t.Fatalf("SelectGitWorktree(wt-b) error: %v", err)
	}
	close(release)
	<-done

	app.gitMu.Lock()
	entry := app.gitCache[p.ID]
	app.gitMu.Unlock()
	if entry.mode != "manual" || !gitinfo.SameGitDir(entry.pinnedGitDir, wtBGitDir) || entry.branch != "feat/b" {
		t.Fatalf("stale in-flight refresh overwrote manual pin: %+v", entry)
	}
	mu.Lock()
	last := events[len(events)-1]
	mu.Unlock()
	if last["branch"] != "feat/b" || last["manual"] != true {
		t.Fatalf("stale in-flight refresh emitted outdated event: %#v", events)
	}
	_, _, _, _ = mainGitDir, wtADir, wtAGitDir, wtBDir
}

func TestListGitWorktrees_HonorsTimeoutDuringTranscriptScan(t *testing.T) {
	repo, _, _, _, _, _ := setupRepoWithWorktrees(t)
	tmp := t.TempDir()
	hist, err := history.Open(filepath.Join(tmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := hist.Upsert(history.Record{Key: "conv-slow", ConvID: "conv-slow", Name: "repo", Dir: repo}); err != nil {
		t.Fatal(err)
	}
	mgr := pane.New(pane.Deps{
		Start:     func(pty.Options) (pty.Session, error) { return newFakeAppSession(), nil },
		History:   hist,
		Follow:    func(ctx context.Context, _ string, _ func(string)) { <-ctx.Done() },
		CmdExe:    "cmd.exe",
		DataDir:   tmp,
		CtrlCWait: time.Millisecond,
	})
	t.Cleanup(func() { mgr.CloseAll() })
	p, _, err := mgr.Restore("conv-slow", 80, 24)
	if err != nil {
		t.Fatal(err)
	}

	app, _ := newReadyApp(t, state.State{}, hist)
	app.mgr = mgr
	app.gitTimeout = 25 * time.Millisecond

	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	app.updateTranscriptFn = func(*gitinfo.TranscriptState, string, string, string, []gitinfo.Worktree) (string, error) {
		<-block
		return "", nil
	}

	start := time.Now()
	_, err = app.ListGitWorktrees(p.ID)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("ListGitWorktrees on blocked transcript scan = nil error, want timeout error")
	}
	if elapsed > 300*time.Millisecond {
		t.Fatalf("ListGitWorktrees blocked %v on transcript scan, want timeout near 25ms", elapsed)
	}
}

func TestSaveClipboardImageBinding(t *testing.T) {
	app, _ := newReadyApp(t, state.State{}, nil)
	clipDir := filepath.Join(t.TempDir(), "clipboard")
	app.clipDir = clipDir
	app.nowFn = func() time.Time { return time.Date(2026, 12, 3, 20, 30, 0, 0, time.UTC) }
	app.clipToWSLFn = func(p string) (string, error) {
		return "/mnt/c/Users/test/AppData/Local/superTer/clipboard/" + filepath.Base(p), nil
	}

	pngBytes := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0, 0, 0, 0}
	got, err := app.SaveClipboardImage("image/png", base64.StdEncoding.EncodeToString(pngBytes))
	if err != nil {
		t.Fatalf("SaveClipboardImage unexpected error: %v", err)
	}
	if !strings.HasPrefix(got.WinPath, clipDir) || !strings.HasSuffix(got.WinPath, ".png") {
		t.Fatalf("unexpected WinPath: %q", got.WinPath)
	}
	if !strings.HasPrefix(got.WSLPath, "/mnt/c/Users/test/AppData/Local/superTer/clipboard/clip-") {
		t.Fatalf("unexpected WSLPath: %q", got.WSLPath)
	}
	if got.Size != int64(len(pngBytes)) {
		t.Fatalf("Size = %d, want %d", got.Size, len(pngBytes))
	}

	if _, err := app.SaveClipboardImage("image/png", base64.StdEncoding.EncodeToString([]byte("not-img"))); err == nil {
		t.Fatal("expected error for invalid image payload")
	}
}

func TestChangePaneDirRefreshesGitPathsAndRecentDirs(t *testing.T) {
	tmp := t.TempDir()
	repoDir := filepath.Join(tmp, "repoA")
	plainDir := filepath.Join(tmp, "plainB")
	if err := os.MkdirAll(filepath.Join(repoDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "old.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plainDir, "new.txt"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}

	hist, err := history.Open(filepath.Join(tmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	app, _ := newReadyApp(t, state.State{}, hist)
	var mu sync.Mutex
	type rawEv struct {
		name    string
		payload any
	}
	var events []rawEv
	app.emitFn = func(name string, payload any) {
		mu.Lock()
		events = append(events, rawEv{name: name, payload: payload})
		mu.Unlock()
	}
	mgr := pane.New(pane.Deps{
		Start:     func(pty.Options) (pty.Session, error) { return newFakeAppSession(), nil },
		History:   hist,
		Events:    emitter{app},
		Follow:    func(ctx context.Context, _ string, _ func(string)) { <-ctx.Done() },
		CmdExe:    "cmd.exe",
		DataDir:   tmp,
		CtrlCWait: time.Millisecond,
	})
	t.Cleanup(func() { mgr.CloseAll() })
	app.mgr = mgr

	info, err := app.CreatePane(repoDir, string(pane.ModeAgy), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	app.RefreshGit(info.ID)
	if got := app.ResolvePaths(info.ID, []string{"old.txt"}); got[0] == "" {
		t.Fatalf("expected old.txt to resolve before ChangePaneDir, got %#v", got)
	}

	// Invalid dir rejected.
	if _, err := app.ChangePaneDir(info.ID, filepath.Join(tmp, "missing"), 80, 24); err == nil {
		t.Fatal("expected error for missing directory")
	}

	// Same dir is a no-op.
	sameRes, err := app.ChangePaneDir(info.ID, repoDir, 80, 24)
	if err != nil || sameRes.Changed {
		t.Fatalf("same dir ChangePaneDir = (%+v, %v), want Changed=false", sameRes, err)
	}

	// Switch from Git repo to non-Git dir clears branch, invalidates path cache, records recent dir, emits restarted.
	res, err := app.ChangePaneDir(info.ID, plainDir, 90, 28)
	if err != nil {
		t.Fatalf("ChangePaneDir error: %v", err)
	}
	if !res.Changed || res.Pane.Dir != plainDir || res.Pane.ID != info.ID {
		t.Fatalf("ChangePaneDir res = %+v", res)
	}
	if recent := app.ListRecentDirs(); len(recent) == 0 || recent[0] != plainDir {
		t.Fatalf("ListRecentDirs() = %#v, want %q first", recent, plainDir)
	}
	// ResolvePaths now uses plainDir (new.txt exists, old.txt cleared).
	resolved := app.ResolvePaths(info.ID, []string{"old.txt", "new.txt"})
	if resolved[0] != "" || resolved[1] == "" {
		t.Fatalf("ResolvePaths after dir switch = %#v", resolved)
	}
	// Verify pane:restarted and clearing pane:git (branch="") were emitted.
	mu.Lock()
	defer mu.Unlock()
	sawRestarted := false
	lastGitBranch := "unset"
	for _, ev := range events {
		if ev.name == "pane:restarted" {
			sawRestarted = true
		}
		if ev.name == "pane:git" {
			if m, ok := ev.payload.(map[string]any); ok {
				if b, ok := m["branch"].(string); ok {
					lastGitBranch = b
				}
			}
		}
	}
	if !sawRestarted {
		t.Fatalf("expected pane:restarted event, got %#v", events)
	}
	if lastGitBranch != "" {
		t.Fatalf("expected last pane:git branch to be cleared to \"\", got %q", lastGitBranch)
	}
}

func TestGuardOnceAndResumePaneBinding(t *testing.T) {
	tmp := t.TempDir()
	os.MkdirAll(filepath.Join(tmp, "panes"), 0o755)
	hist, err := history.Open(filepath.Join(tmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	app, _ := newReadyApp(t, state.State{}, hist)
	var mu sync.Mutex
	var agyStates []map[string]string
	var alerts []string
	app.emitFn = func(name string, payload any) {
		mu.Lock()
		defer mu.Unlock()
		if name == "pane:agy-state" {
			if m, ok := payload.(map[string]string); ok {
				agyStates = append(agyStates, m)
			}
		}
		if name == "pane:alert" {
			if m, ok := payload.(map[string]string); ok {
				alerts = append(alerts, m["message"])
			}
		}
	}

	var procsMu sync.Mutex
	procs := []psguard.Proc{{PID: 1, PPID: 0, Exe: "cmd.exe"}, {PID: 2, PPID: 1, Exe: "wsl.exe"}}
	app.snapshotFn = func() ([]psguard.Proc, error) {
		procsMu.Lock()
		defer procsMu.Unlock()
		return append([]psguard.Proc(nil), procs...), nil
	}

	mgr := pane.New(pane.Deps{
		Start:     func(pty.Options) (pty.Session, error) { return newFakeAppSession(), nil },
		History:   hist,
		Events:    emitter{app},
		HasWSL:    app.hasWSLForPID,
		Follow:    func(ctx context.Context, _ string, _ func(string)) { <-ctx.Done() },
		CmdExe:    "cmd.exe",
		DataDir:   tmp,
		CtrlCWait: time.Millisecond,
	})
	t.Cleanup(func() { mgr.CloseAll() })
	app.mgr = mgr

	info, err := app.CreatePane(tmp, string(pane.ModeAgy), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	reported := map[uint32]bool{}

	// Tick 1: wsl.exe running -> agy-state running; ResumePane(force=false) returns AlreadyRunning=true.
	app.guardOnce(reported)
	resRun, err := app.ResumePane(info.ID, 80, 24, false)
	if err != nil || !resRun.AlreadyRunning {
		t.Fatalf("ResumePane while running = (%+v, %v), want AlreadyRunning=true", resRun, err)
	}

	// Remove wsl.exe and add powershell.exe to verify both checks work in the same snapshot.
	procsMu.Lock()
	procs = []psguard.Proc{{PID: 1, PPID: 0, Exe: "cmd.exe"}, {PID: 3, PPID: 1, Exe: "powershell.exe"}}
	procsMu.Unlock()
	app.guardOnce(reported)
	app.guardOnce(reported)

	mu.Lock()
	gotStates := append([]map[string]string(nil), agyStates...)
	gotAlerts := append([]string(nil), alerts...)
	mu.Unlock()
	if len(gotAlerts) != 1 {
		t.Fatalf("expected 1 powershell alert, got %#v", gotAlerts)
	}
	if len(gotStates) == 0 || gotStates[len(gotStates)-1]["state"] != "exited" {
		t.Fatalf("expected agy-state exited, got %#v", gotStates)
	}

	// ResumePane now restarts cleanly in-place.
	resOK, err := app.ResumePane(info.ID, 80, 24, false)
	if err != nil || resOK.AlreadyRunning || resOK.Pane.ID != info.ID {
		t.Fatalf("ResumePane after exit = (%+v, %v)", resOK, err)
	}
}

func TestGetUsageBinding(t *testing.T) {
	app, _ := newReadyApp(t, state.State{}, nil)
	app.nowFn = func() time.Time { return time.Date(2026, 12, 8, 8, 35, 0, 0, time.UTC) }
	app.runUsageFn = func(context.Context) ([]byte, error) {
		return []byte(`{"status":"SUCCESS","response":"ok","command":{"name":"usage","data":{"description":"d","groups":[{"name":"Gemini Models","buckets":[{"id":"g-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0.8,"reset_time":"2026-12-08T12:00:00Z"}]}]}}}`), nil
	}

	rep, err := app.GetUsage()
	if err != nil {
		t.Fatalf("GetUsage error: %v", err)
	}
	if len(rep.Groups) != 1 || rep.Groups[0].Buckets[0].RemainingFraction != 0.8 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	var _ usage.Report = rep

	app.runUsageFn = func(context.Context) ([]byte, error) {
		return []byte("auth failed"), errors.New("exit status 1")
	}
	if _, err := app.GetUsage(); err == nil {
		t.Fatal("expected error when usage command fails")
	}
}

func TestAppAutoTitleLifecycle(t *testing.T) {
	tmp := t.TempDir()
	brainRoot := filepath.Join(tmp, "brain")
	workDir := filepath.Join(tmp, "proj")
	os.MkdirAll(workDir, 0o755)
	os.MkdirAll(filepath.Join(tmp, "panes"), 0o755)

	hist, err := history.Open(filepath.Join(tmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	app, _ := newReadyApp(t, state.State{}, hist)
	app.brainRoot = brainRoot

	type renamedEv struct {
		id   string
		name string
	}
	var evMu sync.Mutex
	var renames []renamedEv
	app.emitFn = func(event string, payload any) {
		if event == "pane:renamed" {
			if m, ok := payload.(map[string]string); ok {
				evMu.Lock()
				renames = append(renames, renamedEv{id: m["id"], name: m["name"]})
				evMu.Unlock()
			}
		}
	}

	var followMu sync.Mutex
	follows := map[string]func(string){}
	mgr := pane.New(pane.Deps{
		Start:   func(pty.Options) (pty.Session, error) { return newFakeAppSession(), nil },
		History: hist,
		Events:  emitter{app},
		Follow: func(ctx context.Context, path string, onChange func(string)) {
			followMu.Lock()
			follows[path] = onChange
			followMu.Unlock()
			<-ctx.Done()
		},
		CmdExe:    "cmd.exe",
		DataDir:   tmp,
		CtrlCWait: time.Millisecond,
	})
	t.Cleanup(func() { mgr.CloseAll() })
	app.mgr = mgr

	writeTranscript := func(convID string, userMsgs ...string) {
		p := app.transcriptPath(convID)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for i, msg := range userMsgs {
			fmt.Fprintf(&b, `{"step_index":%d,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"<USER_REQUEST>\n%s\n</USER_REQUEST>"}`+"\n", i, msg)
		}
		if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	waitRename := func(paneID, want string) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			evMu.Lock()
			for _, ev := range renames {
				if ev.id == paneID && ev.name == want {
					evMu.Unlock()
					return
				}
			}
			evMu.Unlock()
			time.Sleep(5 * time.Millisecond)
		}
		evMu.Lock()
		defer evMu.Unlock()
		t.Fatalf("timed out waiting for pane:renamed(%s, %q), got %+v", paneID, want, renames)
	}

	var sumMu sync.Mutex
	var prompts []string
	var blockConv2 chan struct{}
	var startedConv2 chan struct{}
	app.runTitleFn = func(ctx context.Context, prompt string) ([]byte, error) {
		sumMu.Lock()
		prompts = append(prompts, prompt)
		blk := blockConv2
		st2 := startedConv2
		sumMu.Unlock()

		if strings.Contains(prompt, "手动拦截测试") && blk != nil {
			close(st2)
			select {
			case <-blk:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		count := strings.Count(prompt, "[第")
		title := fmt.Sprintf("标题%d", count)
		if strings.Contains(prompt, "旧记录问题1") {
			title = "旧记录总结"
		}
		return []byte(fmt.Sprintf(`{"event":"result","result":{"status":"SUCCESS","response":"%s\n"}}`, title)), nil
	}
	app.initAutoTitle()

	triggerConv := func(paneID, convID string) {
		t.Helper()
		logPath := filepath.Join(tmp, "panes", paneID+".log")
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			followMu.Lock()
			fn := follows[logPath]
			followMu.Unlock()
			if fn != nil {
				fn(convID)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("follow not registered for %s", logPath)
	}

	ctx := context.Background()

	// 1. Progressive 1 -> 2 -> 3 auto-titling, then freeze at 4.
	p1, err := app.CreatePane(workDir, string(pane.ModeAgy), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	triggerConv(p1.ID, "conv-1")

	writeTranscript("conv-1", "需求一")
	app.titleSched.Step(ctx)
	waitRename(p1.ID, "标题1")
	if rec, ok := hist.Get("conv-1"); !ok || rec.Name != "标题1" || rec.NameSource != "auto" || rec.AutoTitleCount != 1 {
		t.Fatalf("history after turn 1 = %+v ok=%v", rec, ok)
	}

	writeTranscript("conv-1", "需求一", "补充二")
	app.titleSched.Step(ctx)
	waitRename(p1.ID, "标题2")

	writeTranscript("conv-1", "需求一", "补充二", "最终三")
	app.titleSched.Step(ctx)
	waitRename(p1.ID, "标题3")
	if rec, ok := hist.Get("conv-1"); !ok || rec.Name != "标题3" || rec.NameSource != "auto" || rec.AutoTitleCount != 3 {
		t.Fatalf("history after turn 3 = %+v ok=%v", rec, ok)
	}

	writeTranscript("conv-1", "需求一", "补充二", "最终三", "第四条不应重算")
	app.titleSched.Step(ctx)
	time.Sleep(30 * time.Millisecond)
	sumMu.Lock()
	callsAfter4 := len(prompts)
	sumMu.Unlock()
	if callsAfter4 != 3 {
		t.Fatalf("turn 4 triggered extra summary: calls=%d", callsAfter4)
	}

	// 2. Manual rename while in-flight prevents auto-title overwrite.
	sumMu.Lock()
	blockConv2 = make(chan struct{})
	startedConv2 = make(chan struct{})
	sumMu.Unlock()
	p2, err := app.CreatePane(workDir, string(pane.ModeAgy), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	triggerConv(p2.ID, "conv-2")
	writeTranscript("conv-2", "手动拦截测试")
	app.titleSched.Step(ctx)
	<-startedConv2

	if err := app.RenamePane(p2.ID, "手工标题"); err != nil {
		t.Fatal(err)
	}
	close(blockConv2)
	time.Sleep(30 * time.Millisecond)
	if rec, ok := hist.Get("conv-2"); !ok || rec.Name != "手工标题" || rec.NameSource != "manual" {
		t.Fatalf("manual rename overwritten: %+v ok=%v", rec, ok)
	}
	evMu.Lock()
	sawManualEvent := false
	for _, ev := range renames {
		if ev.id == p2.ID {
			if ev.name == "手工标题" {
				sawManualEvent = true
			} else {
				evMu.Unlock()
				t.Fatalf("unexpected auto pane:renamed on manually renamed pane: %+v", ev)
			}
		}
	}
	evMu.Unlock()
	if !sawManualEvent {
		t.Fatal("expected authoritative pane:renamed event for manual rename")
	}

	// 3. Restoring legacy unnamed history record with 5 turns summarizes once using first 3 turns.
	if err := hist.Upsert(history.Record{
		Key:    "conv-old",
		ConvID: "conv-old",
		Name:   "proj",
		Dir:    workDir,
	}); err != nil {
		t.Fatal(err)
	}
	writeTranscript("conv-old", "旧记录问题1", "旧记录问题2", "旧记录问题3", "旧记录问题4", "旧记录问题5")
	restored, err := app.RestoreFromHistory("conv-old", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	app.titleSched.Step(ctx)
	waitRename(restored.Pane.ID, "旧记录总结")
	if rec, ok := hist.Get("conv-old"); !ok || rec.Name != "旧记录总结" || rec.NameSource != "auto" || rec.AutoTitleCount != 3 {
		t.Fatalf("legacy restored history = %+v ok=%v", rec, ok)
	}
	sumMu.Lock()
	lastPrompt := prompts[len(prompts)-1]
	sumMu.Unlock()
	if !strings.Contains(lastPrompt, "旧记录问题3") || strings.Contains(lastPrompt, "旧记录问题4") {
		t.Fatalf("restored prompt should contain only first 3 turns:\n%s", lastPrompt)
	}
}

func TestExecTitleCmdCancelsGrandchildPromptly(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()

	// Spawn a shell that spawns a background grandchild inheriting stdout/stderr pipes.
	cmd := exec.CommandContext(ctx, "sh", "-c", "sleep 30 & wait")
	start := time.Now()
	_, err := execTitleCmd(ctx, cmd)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	if elapsed > 3*time.Second {
		t.Fatalf("execTitleCmd hung waiting on grandchild pipes: elapsed=%v", elapsed)
	}
}

func TestOpenExternalURLBinding(t *testing.T) {
	app, _ := newReadyApp(t, state.State{}, nil)
	var opened []string
	var openErr error
	app.openURLFn = func(u string) error {
		opened = append(opened, u)
		return openErr
	}

	// Valid http and https URLs are trimmed and forwarded to openURLFn.
	for _, raw := range []string{
		"https://example.com/path?a=1&b=2#sec",
		"  http://localhost:3000/test  ",
		"HTTPS://[::1]:8080/health",
	} {
		if err := app.OpenExternalURL(raw); err != nil {
			t.Fatalf("OpenExternalURL(%q) unexpected error: %v", raw, err)
		}
	}
	wantOpened := []string{
		"https://example.com/path?a=1&b=2#sec",
		"http://localhost:3000/test",
		"HTTPS://[::1]:8080/health",
	}
	if !reflect.DeepEqual(opened, wantOpened) {
		t.Fatalf("opened = %#v, want %#v", opened, wantOpened)
	}

	// Non-http(s), missing host, empty, or control-char URLs must be rejected without calling openURLFn.
	opened = nil
	for _, bad := range []string{
		"",
		"   ",
		"javascript:alert(1)",
		"file:///C:/Windows/System32/calc.exe",
		"vscode://file/D:/a.go",
		"https://",
		"http:///no-host",
		"https://example.com/a\nb",
		"example.com/no-scheme",
	} {
		if err := app.OpenExternalURL(bad); err == nil {
			t.Errorf("OpenExternalURL(%q) expected error, got nil", bad)
		}
	}
	if len(opened) != 0 {
		t.Fatalf("rejected URLs must not invoke openURLFn, got %#v", opened)
	}

	// Backend openURL failure surfaces a clear error message.
	openErr = errors.New("ShellExecuteW failed")
	err := app.OpenExternalURL("https://example.com")
	if err == nil || !strings.Contains(err.Error(), "无法在浏览器打开") {
		t.Fatalf("expected user-facing browser open error, got %v", err)
	}
}

func TestSetPanePermissionPolicyBinding(t *testing.T) {
	tmp := t.TempDir()
	os.MkdirAll(filepath.Join(tmp, "panes"), 0o755)
	hist, err := history.Open(filepath.Join(tmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	app, _ := newReadyApp(t, state.State{}, hist)
	var mu sync.Mutex
	var policyEvents []map[string]string
	app.emitFn = func(name string, payload any) {
		if name != "pane:permission-policy" {
			return
		}
		if m, ok := payload.(map[string]string); ok {
			mu.Lock()
			policyEvents = append(policyEvents, m)
			mu.Unlock()
		}
	}
	mgr := pane.New(pane.Deps{
		Start:     func(pty.Options) (pty.Session, error) { return newFakeAppSession(), nil },
		History:   hist,
		Events:    emitter{app},
		Follow:    func(ctx context.Context, _ string, _ func(string)) { <-ctx.Done() },
		CmdExe:    "cmd.exe",
		DataDir:   tmp,
		LogDirWSL: "/mnt/c/superTer/panes",
		CtrlCWait: time.Millisecond,
	})
	t.Cleanup(func() { mgr.CloseAll() })
	app.mgr = mgr

	info, err := app.CreatePane(tmp, string(pane.ModeAgy), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if info.PermissionPolicy != "auto" {
		t.Fatalf("initial permissionPolicy = %q, want auto", info.PermissionPolicy)
	}

	got, err := app.SetPanePermissionPolicy(info.ID, "deny", 80, 24)
	if err != nil || got.Policy != "deny" || got.Restarted {
		t.Fatalf("SetPanePermissionPolicy(deny) = (%+v, %v), want ({deny false}, nil)", got, err)
	}

	got, err = app.SetPanePermissionPolicy(info.ID, "allow_all", 80, 24)
	if err != nil || got.Policy != "allow_all" || !got.Restarted {
		t.Fatalf("SetPanePermissionPolicy(allow_all) = (%+v, %v), want ({allow_all true}, nil)", got, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(policyEvents) != 2 || policyEvents[0]["policy"] != "deny" || policyEvents[1]["policy"] != "allow_all" {
		t.Fatalf("pane:permission-policy events = %#v", policyEvents)
	}
}

func TestAppDeleteHistoryDirAndBatch(t *testing.T) {
	tmp := t.TempDir()
	hist, err := history.Open(filepath.Join(tmp, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	for _, r := range []history.Record{
		{Key: "a1", ConvID: "a1", Name: "alpha-1", Dir: `D:\project\alpha`, ClosedAt: base},
		{Key: "a2", ConvID: "a2", Name: "alpha-2", Dir: `d:/project/alpha/`, ClosedAt: base.Add(time.Minute)},
		{Key: "b1", ConvID: "b1", Name: "beta-1", Dir: `D:\project\beta`, ClosedAt: base.Add(2 * time.Minute)},
		{Key: "b2", ConvID: "b2", Name: "beta-2", Dir: `D:\project\beta`, ClosedAt: base.Add(3 * time.Minute)},
	} {
		if err := hist.Upsert(r); err != nil {
			t.Fatal(err)
		}
	}

	app, _ := newReadyApp(t, state.State{}, hist)

	deleted, err := app.DeleteHistoryDir(`D:\project\alpha`)
	if err != nil || deleted != 2 {
		t.Fatalf("DeleteHistoryDir = (%d, %v), want (2, nil)", deleted, err)
	}
	if got := app.ListHistory(""); len(got) != 2 || got[0].Key != "b2" || got[1].Key != "b1" {
		t.Fatalf("ListHistory after DeleteHistoryDir = %+v", got)
	}

	deleted, err = app.DeleteHistoryBatch([]string{"b1"})
	if err != nil || deleted != 1 {
		t.Fatalf("DeleteHistoryBatch = (%d, %v), want (1, nil)", deleted, err)
	}
	if got := app.ListHistory(""); len(got) != 1 || got[0].Key != "b2" {
		t.Fatalf("ListHistory after DeleteHistoryBatch = %+v", got)
	}
}
