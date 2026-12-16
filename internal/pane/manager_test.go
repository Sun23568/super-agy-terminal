package pane

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"superter/internal/history"
	"superter/internal/perm"
	"superter/internal/pty"
)

const cmdExe = `C:\Windows\System32\cmd.exe`

// ---- fakes ----

type fakeSession struct {
	mu      sync.Mutex
	pid     int
	written []byte
	closed  bool
	readCh  chan []byte
	exitCh  chan struct{}
	once    sync.Once
}

func newFakeSession() *fakeSession {
	return &fakeSession{pid: 1, readCh: make(chan []byte, 8), exitCh: make(chan struct{})}
}
func (s *fakeSession) Read(p []byte) (int, error) {
	b, ok := <-s.readCh
	if !ok {
		return 0, io.EOF
	}
	return copy(p, b), nil
}
func (s *fakeSession) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.written = append(s.written, p...)
	return len(p), nil
}
func (s *fakeSession) Resize(int, int) error { return nil }
func (s *fakeSession) PID() int              { return s.pid }
func (s *fakeSession) Wait() (int, error)    { <-s.exitCh; return 0, nil }
func (s *fakeSession) exit()                 { s.once.Do(func() { close(s.exitCh); close(s.readCh) }) }
func (s *fakeSession) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.exit()
	return nil
}
func (s *fakeSession) Written() string { s.mu.Lock(); defer s.mu.Unlock(); return string(s.written) }
func (s *fakeSession) Closed() bool    { s.mu.Lock(); defer s.mu.Unlock(); return s.closed }

type restartedEvent struct {
	info   Info
	reason string
}

type agyStateEvent struct {
	id    string
	state AgyState
}

type renamedEvent struct {
	id   string
	name string
}

type permPolicyEvent struct {
	id     string
	policy string
}

type fakeEvents struct {
	mu           sync.Mutex
	exits        []string
	exitC        chan string
	restarts     []restartedEvent
	agyStates    []agyStateEvent
	renames      []renamedEvent
	permPolicies []permPolicyEvent
}

func (e *fakeEvents) Data(string, []byte) {}
func (e *fakeEvents) Conv(string, string) {}
func (e *fakeEvents) Exit(id string) {
	e.mu.Lock()
	e.exits = append(e.exits, id)
	e.mu.Unlock()
	e.exitC <- id
}
func (e *fakeEvents) Restarted(info Info, reason string) {
	e.mu.Lock()
	e.restarts = append(e.restarts, restartedEvent{info: info, reason: reason})
	e.mu.Unlock()
}
func (e *fakeEvents) AgyState(id string, state AgyState) {
	e.mu.Lock()
	e.agyStates = append(e.agyStates, agyStateEvent{id: id, state: state})
	e.mu.Unlock()
}
func (e *fakeEvents) Renamed(id, name string) {
	e.mu.Lock()
	e.renames = append(e.renames, renamedEvent{id: id, name: name})
	e.mu.Unlock()
}
func (e *fakeEvents) PermissionPolicy(id, policy string) {
	e.mu.Lock()
	e.permPolicies = append(e.permPolicies, permPolicyEvent{id: id, policy: policy})
	e.mu.Unlock()
}

type env struct {
	t        *testing.T
	m        *Manager
	hist     *history.Store
	ev       *fakeEvents
	mu       sync.Mutex
	starts   []pty.Options
	sessions []*fakeSession
	kills    []string
	follows  map[string]func(string) // keyed by log path
	now      time.Time
	jsonl    string

	killDelay  time.Duration
	killBlock  chan struct{}
	startDelay time.Duration
	startErr   error
	hasWSLFn   func(pid uint32) (bool, bool)
	nextPID    int
}

func newEnv(t *testing.T) *env {
	dir := t.TempDir()
	h, err := history.Open(filepath.Join(dir, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, hist: h, ev: &fakeEvents{exitC: make(chan string, 16)}, follows: map[string]func(string){},
		now: time.Date(2026, 12, 1, 21, 0, 0, 0, time.UTC), jsonl: filepath.Join(dir, "history.jsonl"), nextPID: 1}
	os.MkdirAll(filepath.Join(dir, "panes"), 0o755)
	e.m = New(Deps{
		Start: func(o pty.Options) (pty.Session, error) {
			e.mu.Lock()
			d := e.startDelay
			sErr := e.startErr
			e.mu.Unlock()
			time.Sleep(d)
			if sErr != nil {
				return nil, sErr
			}
			e.mu.Lock()
			defer e.mu.Unlock()
			s := newFakeSession()
			s.pid = e.nextPID
			e.nextPID++
			e.starts = append(e.starts, o)
			e.sessions = append(e.sessions, s)
			return s, nil
		},
		History: h,
		Events:  e.ev,
		Now:     func() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.now },
		HasWSL: func(pid uint32) (bool, bool) {
			e.mu.Lock()
			fn := e.hasWSLFn
			e.mu.Unlock()
			if fn != nil {
				return fn(pid)
			}
			return false, false
		},
		KillInWSL: func(p string) error {
			e.mu.Lock()
			e.kills = append(e.kills, p)
			d, b := e.killDelay, e.killBlock
			e.mu.Unlock()
			time.Sleep(d)
			if b != nil {
				<-b
			}
			return nil
		},
		Follow: func(ctx context.Context, path string, onChange func(string)) {
			e.mu.Lock()
			e.follows[path] = onChange
			e.mu.Unlock()
			<-ctx.Done()
		},
		CmdExe:       cmdExe,
		BaseEnv:      []string{`Path=C:\Windows;C:\tools`, "USERPROFILE=C:\\Users\\u"},
		ShimDir:      `C:\data\shim`,
		DataDir:      dir,
		LogDirWSL:    "/mnt/c/data/panes",
		HistoryJSONL: e.jsonl,
		CtrlCWait:    10 * time.Millisecond,
	})
	return e
}

func (e *env) conv(paneID, convID string) {
	path := filepath.Join(e.m.d.DataDir, "panes", paneID+".log")
	deadline := time.Now().Add(2 * time.Second)
	for {
		e.mu.Lock()
		f := e.follows[path]
		e.mu.Unlock()
		if f != nil {
			f(convID)
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("follow not registered for %s", path)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (e *env) waitExit(id string) {
	select {
	case got := <-e.ev.exitC:
		if got != id {
			e.t.Fatalf("exit %q want %q", got, id)
		}
	case <-time.After(2 * time.Second):
		e.t.Fatal("no exit event")
	}
}

func (e *env) create(dir string, mode Mode) Info {
	info, err := e.m.Create(dir, mode, 80, 24)
	if err != nil {
		e.t.Fatal(err)
	}
	return info
}

func (e *env) startCount() int { e.mu.Lock(); defer e.mu.Unlock(); return len(e.starts) }
func (e *env) lastStart() pty.Options {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.starts[len(e.starts)-1]
}
func (e *env) killList() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string{}, e.kills...)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func envGet(env []string, key string) (string, bool) {
	for _, kv := range env {
		if i := strings.IndexByte(kv, '='); i > 0 && strings.EqualFold(kv[:i], key) {
			return kv[i+1:], true
		}
	}
	return "", false
}

// ---- tests ----

func TestCreateAgyCommandAndEnv(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\project\superTer`, ModeAgy)
	o := e.lastStart()
	if o.CmdLine != cmdExe+" /k agy" {
		t.Fatalf("cmdline %q", o.CmdLine)
	}
	if v, _ := envGet(o.Env, "SUPERTER_PANE_ID"); v != info.ID {
		t.Fatalf("pane id env %q", v)
	}
	if v, _ := envGet(o.Env, "PATH"); !strings.HasPrefix(v, `C:\data\shim;C:\Windows`) {
		t.Fatalf("path %q", v)
	}
	if o.Dir != `D:\project\superTer` || info.Name != "superTer" || info.Color == "" {
		t.Fatalf("%+v %+v", o, info)
	}
}

func TestCreatePlain(t *testing.T) {
	e := newEnv(t)
	e.create(`D:\x`, ModePlain)
	if got := e.lastStart().CmdLine; got != cmdExe {
		t.Fatalf("%q", got)
	}
}

func TestDefaultNamesUnique(t *testing.T) {
	e := newEnv(t)
	a := e.create(`D:\project\superTer`, ModeAgy)
	b := e.create(`D:\project\superTer`, ModeAgy)
	if a.Name != "superTer" || b.Name != "superTer-2" || a.Color == b.Color {
		t.Fatalf("%+v %+v", a, b)
	}
}

func TestCloseRunsKillSequence(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\x`, ModeAgy)
	s := e.sessions[0]
	if err := e.m.Close(info.ID); err != nil {
		t.Fatal(err)
	}
	e.waitExit(info.ID)
	if !strings.HasPrefix(s.Written(), "\x03\x03") || !s.Closed() {
		t.Fatalf("written %q closed %v", s.Written(), s.Closed())
	}
	k := e.killList()
	if len(k) != 1 || k[0] != "/mnt/c/data/panes/"+info.ID+".log" {
		t.Fatalf("kills %v", k)
	}
	if len(e.m.List()) != 0 {
		t.Fatal("pane still listed")
	}
}

func TestCloseWritesHistory(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\x`, ModeAgy)
	e.conv(info.ID, "c1")
	e.m.Rename(info.ID, "支付接口重构")
	e.m.Close(info.ID)
	e.waitExit(info.ID)
	r, ok := e.hist.Get("c1")
	if !ok || r.Name != "支付接口重构" || r.Color != info.Color || r.Dir != `D:\x` || r.ConvID != "c1" || r.PaneID != info.ID {
		t.Fatalf("%+v %v", r, ok)
	}
}

func TestConversationSwitchArchivesPrevious(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\x`, ModeAgy)
	e.conv(info.ID, "c1")
	e.conv(info.ID, "c2")
	if _, ok := e.hist.Get("c1"); !ok {
		t.Fatal("c1 not archived on switch")
	}
	e.m.Close(info.ID)
	e.waitExit(info.ID)
	if _, ok := e.hist.Get("c2"); !ok {
		t.Fatal("c2 not archived on close")
	}
}

func TestCloseWithoutConvUsesFallback(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\p`, ModeAgy)
	ts := e.now.Add(time.Minute).UnixMilli()
	os.WriteFile(e.jsonl, []byte(`{"timestamp":`+itoa(ts)+`,"workspace":"/mnt/d/p","conversationId":"c9"}`+"\n"), 0o644)
	e.mu.Lock()
	e.now = e.now.Add(5 * time.Minute)
	e.mu.Unlock()
	e.m.Close(info.ID)
	e.waitExit(info.ID)
	if _, ok := e.hist.Get("c9"); !ok {
		t.Fatalf("fallback not used: %+v", e.hist.List(""))
	}
}

func TestCloseAgyWithoutConvDoesNotWriteHistory(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\p`, ModeAgy)
	e.m.Close(info.ID)
	e.waitExit(info.ID)
	if l := e.hist.List(""); len(l) != 0 {
		t.Fatalf("expected empty history, got %+v", l)
	}
}

func TestClosePlainWithoutConvDoesNotWriteHistory(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\p`, ModePlain)
	e.m.Close(info.ID)
	e.waitExit(info.ID)
	if l := e.hist.List(""); len(l) != 0 {
		t.Fatalf("expected empty history, got %+v", l)
	}
}

func TestConvPersistedImmediatelyWithoutClose(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\x`, ModeAgy)
	e.conv(info.ID, "c1")
	r, ok := e.hist.Get("c1")
	if !ok || r.Name != info.Name || r.Color != info.Color || r.Dir != `D:\x` || r.ConvID != "c1" || r.PaneID != info.ID {
		t.Fatalf("not persisted immediately: %+v %v", r, ok)
	}
	if err := e.m.Rename(info.ID, "影联影像"); err != nil {
		t.Fatal(err)
	}
	if err := e.m.SetColor(info.ID, "#abcdef"); err != nil {
		t.Fatal(err)
	}
	r, ok = e.hist.Get("c1")
	if !ok || r.Name != "影联影像" || r.Color != "#abcdef" {
		t.Fatalf("rename/color not persisted immediately: %+v %v", r, ok)
	}
}

func TestRestoreFocusesOpenConversation(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\x`, ModeAgy)
	e.conv(info.ID, "c1")
	e.conv(info.ID, "c2") // c1 archived, c2 persisted immediately while still open
	got, focus, err := e.m.Restore("c1", 80, 24)
	if err != nil || focus {
		t.Fatalf("c1 is closed conversation; got focus=%v err=%v", focus, err)
	}
	got, focus, err = e.m.Restore("c2", 80, 24)
	if err != nil || !focus || got.ID != info.ID {
		t.Fatalf("%+v %v %v", got, focus, err)
	}
	if e.startCount() != 2 {
		t.Fatalf("starts %d", e.startCount())
	}
}

func TestRestoreResumesClosed(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\x`, ModeAgy)
	e.conv(info.ID, "c1")
	e.m.SetColor(info.ID, "#123456")
	e.m.Close(info.ID)
	e.waitExit(info.ID)
	nKills := len(e.killList())
	got, focus, err := e.m.Restore("c1", 80, 24)
	if err != nil || focus {
		t.Fatal(err, focus)
	}
	if o := e.lastStart(); o.CmdLine != cmdExe+" /k agy -r c1" || o.Dir != `D:\x` {
		t.Fatalf("%+v", o)
	}
	if got.Name != info.Name || got.Color != "#123456" || got.ConvID != "c1" {
		t.Fatalf("%+v", got)
	}
	k := e.killList()
	if len(k) != nKills+1 || k[len(k)-1] != "/mnt/c/data/panes/"+info.ID+".log" {
		t.Fatalf("kills %v", k)
	}
	if _, focus, _ := e.m.Restore("c1", 80, 24); !focus {
		t.Fatal("second restore should focus")
	}
}

func TestRestorePlainRecordKeepsKey(t *testing.T) {
	e := newEnv(t)
	e.hist.Upsert(history.Record{Key: "pane:x", Name: "n", Color: "#111111", Dir: `D:\x`})
	got, _, err := e.m.Restore("pane:x", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if e.lastStart().CmdLine != cmdExe {
		t.Fatalf("%q", e.lastStart().CmdLine)
	}
	e.m.Close(got.ID)
	e.waitExit(got.ID)
	l := e.hist.List("")
	if len(l) != 1 || l[0].Key != "pane:x" {
		t.Fatalf("%+v", l)
	}
}

func TestRestoreUnknownKey(t *testing.T) {
	e := newEnv(t)
	if _, _, err := e.m.Restore("nope", 80, 24); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestProcessExitArchives(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\x`, ModeAgy)
	e.conv(info.ID, "c1")
	s := e.sessions[0]
	s.exit()
	e.waitExit(info.ID)
	if strings.Contains(s.Written(), "\x03") {
		t.Fatal("ctrl+c sent on natural exit")
	}
	if _, ok := e.hist.Get("c1"); !ok {
		t.Fatal("not archived")
	}
}

func TestPIDs(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\a`, ModeAgy)
	if got := e.m.PIDs(); got[1] != info.ID {
		t.Fatalf("%v", got)
	}
}

func TestRestoreArchivedDoesNotKillLivePane(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\x`, ModeAgy)
	e.conv(info.ID, "c1")
	e.conv(info.ID, "c2") // c1 archived, pane still alive running c2
	if _, _, err := e.m.Restore("c1", 80, 24); err != nil {
		t.Fatal(err)
	}
	for _, k := range e.killList() {
		if k == "/mnt/c/data/panes/"+info.ID+".log" {
			t.Fatal("killed agy of a live pane")
		}
	}
}

func TestConcurrentRestoreStartsOnce(t *testing.T) {
	e := newEnv(t)
	e.hist.Upsert(history.Record{Key: "c1", ConvID: "c1", Name: "n", Dir: `D:\x`, PaneID: "pold"})
	e.mu.Lock()
	e.killDelay = 100 * time.Millisecond
	e.mu.Unlock()
	var wg sync.WaitGroup
	focus := make([]bool, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, f, err := e.m.Restore("c1", 80, 24)
			if err != nil {
				t.Error(err)
			}
			focus[i] = f
		}(i)
	}
	wg.Wait()
	if e.startCount() != 1 || focus[0] == focus[1] {
		t.Fatalf("starts=%d focus=%v", e.startCount(), focus)
	}
}

func TestPaneGoneWhileClosing(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\x`, ModeAgy)
	block := make(chan struct{})
	e.mu.Lock()
	e.killBlock = block
	e.mu.Unlock()
	go e.m.Close(info.ID)
	deadline := time.Now().Add(2 * time.Second)
	for len(e.killList()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("kill not reached")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := e.m.Write(info.ID, []byte("x")); !errors.Is(err, ErrNoSuchPane) {
		t.Fatalf("write during close: %v", err)
	}
	if err := e.m.Resize(info.ID, 10, 10); !errors.Is(err, ErrNoSuchPane) {
		t.Fatalf("resize during close: %v", err)
	}
	close(block)
	e.waitExit(info.ID)
}

func TestFallbackSkipsConversationOpenElsewhere(t *testing.T) {
	e := newEnv(t)
	a := e.create(`D:\p`, ModeAgy)
	e.conv(a.ID, "c1")
	b := e.create(`D:\p`, ModeAgy)
	ts := e.now.Add(time.Minute).UnixMilli()
	os.WriteFile(e.jsonl, []byte(`{"timestamp":`+itoa(ts)+`,"workspace":"/mnt/d/p","conversationId":"c1"}`+"\n"), 0o644)
	e.mu.Lock()
	e.now = e.now.Add(5 * time.Minute)
	e.mu.Unlock()
	e.m.Close(b.ID)
	e.waitExit(b.ID)
	l := e.hist.List("")
	if len(l) != 1 || l[0].Key != "c1" || l[0].PaneID != a.ID || l[0].Name != a.Name {
		t.Fatalf("closed empty pane should not overwrite open pane history: %+v", l)
	}
}

func TestConcurrentCreateUniqueNames(t *testing.T) {
	e := newEnv(t)
	e.mu.Lock()
	e.startDelay = 50 * time.Millisecond
	e.mu.Unlock()
	var wg sync.WaitGroup
	infos := make([]Info, 2)
	for i := range infos {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			infos[i], _ = e.m.Create(`D:\project\superTer`, ModeAgy, 80, 24)
		}(i)
	}
	wg.Wait()
	if infos[0].Name == infos[1].Name || infos[0].Color == infos[1].Color {
		t.Fatalf("%+v", infos)
	}
}

func TestCloseAll(t *testing.T) {
	e := newEnv(t)
	a := e.create(`D:\a`, ModeAgy)
	e.conv(a.ID, "c1")
	e.create(`D:\b`, ModeAgy)
	e.m.CloseAll()
	l := e.hist.List("")
	if len(e.m.List()) != 0 || len(l) != 1 || l[0].Key != "c1" {
		t.Fatalf("panes=%v hist=%+v", e.m.List(), l)
	}
}

func TestInfoModeReflectsCreation(t *testing.T) {
	e := newEnv(t)
	if info := e.create(`D:\a`, ModeAgy); info.Mode != "agy" {
		t.Fatalf("Create ModeAgy got Mode=%q, want %q", info.Mode, "agy")
	}
	if info := e.create(`D:\b`, ModePlain); info.Mode != "plain" {
		t.Fatalf("Create ModePlain got Mode=%q, want %q", info.Mode, "plain")
	}
	e.hist.Upsert(history.Record{Key: "c1", ConvID: "c1", Name: "agy-rec", Dir: `D:\c`})
	if info, _, err := e.m.Restore("c1", 80, 24); err != nil || info.Mode != "agy" {
		t.Fatalf("Restore with ConvID got Mode=%q err=%v, want %q", info.Mode, err, "agy")
	}
	e.hist.Upsert(history.Record{Key: "pane:plain", Name: "plain-rec", Dir: `D:\d`})
	if info, _, err := e.m.Restore("pane:plain", 80, 24); err != nil || info.Mode != "plain" {
		t.Fatalf("Restore without ConvID got Mode=%q err=%v, want %q", info.Mode, err, "plain")
	}
}

func TestCreateInjectsStateFileEnvAndCleanup(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\project\superTer`, ModeAgy)
	wantState := filepath.Join(e.m.d.DataDir, "panes", info.ID+".state")
	if v, ok := envGet(e.lastStart().Env, "SUPERTER_STATE_FILE"); !ok || v != wantState {
		t.Fatalf("SUPERTER_STATE_FILE = (%q, %v), want %q", v, ok, wantState)
	}
	if err := os.WriteFile(wantState, []byte("running\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.m.Close(info.ID)
	e.waitExit(info.ID)
	if _, err := os.Stat(wantState); !os.IsNotExist(err) {
		t.Fatalf("state file not removed on close: %v", err)
	}
}

func TestChangeDirCarriesConversationInPlaceAndUpdatesName(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\project\oldRepo`, ModeAgy)
	e.conv(info.ID, "conv-123")
	firstSess := e.sessions[0]

	updated, changed, err := e.m.ChangeDir(info.ID, `D:\project\newRepo`, 100, 30)
	if err != nil {
		t.Fatalf("ChangeDir error: %v", err)
	}
	if !changed {
		t.Fatal("expected changed=true")
	}
	if updated.ID != info.ID || updated.Color != info.Color || updated.ConvID != "conv-123" || updated.Dir != `D:\project\newRepo` || updated.Name != "newRepo" {
		t.Fatalf("updated = %+v", updated)
	}
	if !firstSess.Closed() {
		t.Fatal("old session not closed")
	}
	if o := e.lastStart(); o.Dir != `D:\project\newRepo` || o.CmdLine != cmdExe+" /k agy -r conv-123" || o.Cols != 100 || o.Rows != 30 {
		t.Fatalf("restart opts = %+v", o)
	}
	// Old session closing must not emit Exit or drop pane.
	time.Sleep(30 * time.Millisecond)
	e.ev.mu.Lock()
	exits := len(e.ev.exits)
	restarts := append([]restartedEvent(nil), e.ev.restarts...)
	e.ev.mu.Unlock()
	if exits != 0 {
		t.Fatalf("unexpected exits during ChangeDir: %d", exits)
	}
	if len(restarts) != 1 || restarts[0].reason != "dir" || restarts[0].info.Dir != `D:\project\newRepo` {
		t.Fatalf("restarts = %+v", restarts)
	}
	if rec, ok := e.hist.Get("conv-123"); !ok || rec.Dir != `D:\project\newRepo` || rec.Name != "newRepo" {
		t.Fatalf("history not updated: %+v %v", rec, ok)
	}
	// Same dir (different case / trailing slash) is a no-op.
	startsBefore := e.startCount()
	same, changed2, err := e.m.ChangeDir(info.ID, `d:\project\newRepo\`, 100, 30)
	if err != nil || changed2 || same.Dir != `D:\project\newRepo` || e.startCount() != startsBefore {
		t.Fatalf("same dir should be no-op: same=%+v changed=%v err=%v starts=%d", same, changed2, err, e.startCount())
	}
}

func TestChangeDirPreservesCustomNameAndHandlesPlainAndNoConv(t *testing.T) {
	e := newEnv(t)
	a := e.create(`D:\project\alpha`, ModeAgy)
	if err := e.m.Rename(a.ID, "我的自定义名字"); err != nil {
		t.Fatal(err)
	}
	uA, changed, err := e.m.ChangeDir(a.ID, `D:\project\beta`, 80, 24)
	if err != nil || !changed || uA.Name != "我的自定义名字" || uA.Dir != `D:\project\beta` {
		t.Fatalf("custom name not preserved: %+v changed=%v err=%v", uA, changed, err)
	}
	if o := e.lastStart(); o.CmdLine != cmdExe+" /k agy" || o.Dir != `D:\project\beta` {
		t.Fatalf("agy without conv cmd = %+v", o)
	}

	p := e.create(`D:\project\gamma`, ModePlain)
	uP, changed, err := e.m.ChangeDir(p.ID, `D:\project\delta`, 80, 24)
	if err != nil || !changed || uP.Name != "delta" || uP.Dir != `D:\project\delta` || uP.Mode != "plain" {
		t.Fatalf("plain ChangeDir = %+v changed=%v err=%v", uP, changed, err)
	}
	if o := e.lastStart(); o.CmdLine != cmdExe || o.Dir != `D:\project\delta` {
		t.Fatalf("plain cmd = %+v", o)
	}
}

func TestAgyLivenessDualSignalAndResume(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\project\app`, ModeAgy)
	plain := e.create(`D:\project\app`, ModePlain)
	e.conv(info.ID, "c-live")
	pid := uint32(e.sessions[0].PID())
	stateFile := filepath.Join(e.m.d.DataDir, "panes", info.ID+".state")

	// Mark running via shim + wsl.exe present.
	os.WriteFile(stateFile, []byte("running\r\n"), 0o644)
	e.m.UpdateAgyLiveness(map[uint32]bool{pid: true}, true)

	// Ctrl+Shift+R (force=false) while wsl.exe is still alive returns ErrAgyRunning.
	e.mu.Lock()
	e.hasWSLFn = func(p uint32) (bool, bool) { return p == pid, true }
	e.mu.Unlock()
	if _, err := e.m.Resume(info.ID, 80, 24, false); !errors.Is(err, ErrAgyRunning) {
		t.Fatalf("Resume while running got %v, want ErrAgyRunning", err)
	}
	if _, err := e.m.Resume(plain.ID, 80, 24, true); !errors.Is(err, ErrNotAgyPane) {
		t.Fatalf("Resume on plain got %v, want ErrNotAgyPane", err)
	}

	// Simulate Ctrl+C -> Terminate batch job (Y/N)? where stateFile stays "running" but wsl.exe disappears!
	e.mu.Lock()
	e.hasWSLFn = func(uint32) (bool, bool) { return false, true }
	e.mu.Unlock()
	e.m.UpdateAgyLiveness(map[uint32]bool{}, true) // miss 1: debounce
	e.ev.mu.Lock()
	statesAfter1 := append([]agyStateEvent(nil), e.ev.agyStates...)
	e.ev.mu.Unlock()
	for _, st := range statesAfter1 {
		if st.state == AgyStateExited {
			t.Fatalf("should debounce first miss, got %+v", statesAfter1)
		}
	}
	e.m.UpdateAgyLiveness(map[uint32]bool{}, true) // miss 2: exited!
	e.ev.mu.Lock()
	statesAfter2 := append([]agyStateEvent(nil), e.ev.agyStates...)
	e.ev.mu.Unlock()
	if len(statesAfter2) == 0 || statesAfter2[len(statesAfter2)-1] != (agyStateEvent{id: info.ID, state: AgyStateExited}) {
		t.Fatalf("expected AgyStateExited after 2 misses, got %+v", statesAfter2)
	}

	// Resume now succeeds in-place with agy -r c-live!
	resumed, err := e.m.Resume(info.ID, 90, 28, false)
	if err != nil {
		t.Fatalf("Resume error: %v", err)
	}
	if resumed.ID != info.ID || resumed.ConvID != "c-live" {
		t.Fatalf("resumed = %+v", resumed)
	}
	if o := e.lastStart(); o.CmdLine != cmdExe+" /k agy -r c-live" || o.Dir != `D:\project\app` {
		t.Fatalf("resume start opts = %+v", o)
	}
	if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
		t.Fatalf("stale state file should be removed on restart, err=%v", err)
	}
}

func TestAgyLivenessShimExitImmediateAndManualRestartClears(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\project\app`, ModeAgy)
	pid := uint32(e.sessions[0].PID())
	stateFile := filepath.Join(e.m.d.DataDir, "panes", info.ID+".state")

	// Normal exit writes "exited" to stateFile -> immediate transition without 2-tick wait.
	os.WriteFile(stateFile, []byte("exited\r\n"), 0o644)
	e.m.UpdateAgyLiveness(map[uint32]bool{}, true)
	e.ev.mu.Lock()
	last := e.ev.agyStates[len(e.ev.agyStates)-1]
	e.ev.mu.Unlock()
	if last != (agyStateEvent{id: info.ID, state: AgyStateExited}) {
		t.Fatalf("expected immediate exited from shim marker, got %+v", last)
	}

	// User manually types "agy" in cmd -> wsl.exe returns -> transitions back to running.
	os.WriteFile(stateFile, []byte("running\r\n"), 0o644)
	e.m.UpdateAgyLiveness(map[uint32]bool{pid: true}, true)
	e.ev.mu.Lock()
	last = e.ev.agyStates[len(e.ev.agyStates)-1]
	e.ev.mu.Unlock()
	if last != (agyStateEvent{id: info.ID, state: AgyStateRunning}) {
		t.Fatalf("expected transition back to running, got %+v", last)
	}
}

func TestRestoreResumesExitedOpenPaneInPlace(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\project\app`, ModeAgy)
	e.conv(info.ID, "c-exited")
	stateFile := filepath.Join(e.m.d.DataDir, "panes", info.ID+".state")
	os.WriteFile(stateFile, []byte("exited\r\n"), 0o644)
	e.mu.Lock()
	e.hasWSLFn = func(uint32) (bool, bool) { return false, true }
	e.mu.Unlock()

	startsBefore := e.startCount()
	got, focus, err := e.m.Restore("c-exited", 100, 30)
	if err != nil {
		t.Fatalf("Restore error: %v", err)
	}
	if !focus || got.ID != info.ID {
		t.Fatalf("expected focus existing pane %s, got focus=%v info=%+v", info.ID, focus, got)
	}
	if e.startCount() != startsBefore+1 {
		t.Fatalf("expected in-place restart of exited pane, starts=%d want %d", e.startCount(), startsBefore+1)
	}
	if o := e.lastStart(); o.CmdLine != cmdExe+" /k agy -r c-exited" {
		t.Fatalf("unexpected restart cmd: %+v", o)
	}
}

func TestRestartFailureFinishesPaneCleanly(t *testing.T) {
	e := newEnv(t)
	info := e.create(`D:\project\a`, ModeAgy)
	e.conv(info.ID, "c-fail")
	e.mu.Lock()
	e.startErr = errors.New("boom")
	e.mu.Unlock()

	if _, _, err := e.m.ChangeDir(info.ID, `D:\project\b`, 80, 24); err == nil {
		t.Fatal("expected error from ChangeDir when Start fails")
	}
	e.waitExit(info.ID)
	if e.m.Has(info.ID) {
		t.Fatal("zombie pane still registered after failed restart")
	}
}

func TestAutoRenameGuards(t *testing.T) {
	e := newEnv(t)
	a := e.create(`D:\project\superTer`, ModeAgy)
	plain := e.create(`D:\project\superTer`, ModePlain)
	_ = plain
	e.conv(a.ID, "conv-1")

	cands := e.m.AutoTitleCandidates()
	if len(cands) != 1 || cands[0].PaneID != a.ID || cands[0].ConvID != "conv-1" || cands[0].AutoTitleCount != 0 || cands[0].NameSource != NameSourceDefault {
		t.Fatalf("candidates = %+v", cands)
	}

	if !e.m.AutoRename(a.ID, "conv-1", "标题一", 1) {
		t.Fatal("expected AutoRename turn 1 to succeed")
	}
	e.ev.mu.Lock()
	renames := append([]renamedEvent(nil), e.ev.renames...)
	e.ev.mu.Unlock()
	if len(renames) != 1 || renames[0] != (renamedEvent{id: a.ID, name: "标题一"}) {
		t.Fatalf("renames = %+v", renames)
	}
	if rec, ok := e.hist.Get("conv-1"); !ok || rec.Name != "标题一" || rec.NameSource != string(NameSourceAuto) || rec.AutoTitleCount != 1 {
		t.Fatalf("history after turn 1 = %+v ok=%v", rec, ok)
	}

	// Reject stale turnCount, wrong convID, turnCount > 3, blank title.
	if e.m.AutoRename(a.ID, "conv-1", "重复轮次", 1) {
		t.Fatal("expected stale turnCount 1 to be rejected")
	}
	if e.m.AutoRename(a.ID, "conv-other", "错对话", 2) {
		t.Fatal("expected mismatched convID to be rejected")
	}
	if e.m.AutoRename(a.ID, "conv-1", "超限", 4) {
		t.Fatal("expected turnCount 4 to be rejected")
	}
	if e.m.AutoRename(a.ID, "conv-1", "   ", 2) {
		t.Fatal("expected blank title to be rejected")
	}

	if !e.m.AutoRename(a.ID, "conv-1", "标题三", 3) {
		t.Fatal("expected AutoRename turn 3 to succeed")
	}
	if got := e.m.AutoTitleCandidates(); len(got) != 0 {
		t.Fatalf("expected no candidates after turn 3, got %+v", got)
	}

	// Manual rename locks the pane and blocks AutoRename.
	b := e.create(`D:\project\superTer`, ModeAgy)
	e.conv(b.ID, "conv-2")
	if err := e.m.Rename(b.ID, "我的任务"); err != nil {
		t.Fatal(err)
	}
	if got := e.m.AutoTitleCandidates(); len(got) != 0 {
		t.Fatalf("manual pane should not be candidate: %+v", got)
	}
	if e.m.AutoRename(b.ID, "conv-2", "自动覆盖", 1) {
		t.Fatal("AutoRename must not overwrite manual name")
	}
	if rec, ok := e.hist.Get("conv-2"); !ok || rec.Name != "我的任务" || rec.NameSource != string(NameSourceManual) {
		t.Fatalf("manual history record = %+v ok=%v", rec, ok)
	}
}

func TestChangeDirPreservesAutoTitle(t *testing.T) {
	e := newEnv(t)
	a := e.create(`D:\project\alpha`, ModeAgy)
	e.conv(a.ID, "conv-auto")
	if !e.m.AutoRename(a.ID, "conv-auto", "自动总结标题", 2) {
		t.Fatal("AutoRename failed")
	}
	updated, changed, err := e.m.ChangeDir(a.ID, `D:\project\beta`, 80, 24)
	if err != nil || !changed || updated.Name != "自动总结标题" || updated.Dir != `D:\project\beta` {
		t.Fatalf("ChangeDir on auto-titled pane = (%+v, %v, %v)", updated, changed, err)
	}
	if rec, ok := e.hist.Get("conv-auto"); !ok || rec.Name != "自动总结标题" || rec.NameSource != string(NameSourceAuto) || rec.AutoTitleCount != 2 {
		t.Fatalf("history after ChangeDir = %+v ok=%v", rec, ok)
	}

	def := e.create(`D:\project\gamma`, ModeAgy)
	updatedDef, changedDef, err := e.m.ChangeDir(def.ID, `D:\project\delta`, 80, 24)
	if err != nil || !changedDef || updatedDef.Name != "delta" {
		t.Fatalf("ChangeDir on default pane = (%+v, %v, %v)", updatedDef, changedDef, err)
	}
}

func TestRestoreNamingCompatibility(t *testing.T) {
	e := newEnv(t)
	records := []history.Record{
		{Key: "c-auto2", ConvID: "c-auto2", Name: "进行中标题", NameSource: string(NameSourceAuto), AutoTitleCount: 2, Dir: `D:\project\proj`},
		{Key: "c-auto3", ConvID: "c-auto3", Name: "已完成标题", NameSource: string(NameSourceAuto), AutoTitleCount: 3, Dir: `D:\project\proj`},
		{Key: "c-legacy-def", ConvID: "c-legacy-def", Name: "proj-2", Dir: `D:\project\proj`},
		{Key: "c-legacy-man", ConvID: "c-legacy-man", Name: "支付排查", Dir: `D:\project\proj`},
	}
	for _, r := range records {
		if err := e.hist.Upsert(r); err != nil {
			t.Fatal(err)
		}
	}

	pAuto2, _, err := e.m.Restore("c-auto2", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.m.Restore("c-auto3", 80, 24); err != nil {
		t.Fatal(err)
	}
	pLegDef, _, err := e.m.Restore("c-legacy-def", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	pLegMan, _, err := e.m.Restore("c-legacy-man", 80, 24)
	if err != nil {
		t.Fatal(err)
	}

	cands := e.m.AutoTitleCandidates()
	byID := map[string]AutoTitleCandidate{}
	for _, c := range cands {
		byID[c.PaneID] = c
	}
	if len(byID) != 2 {
		t.Fatalf("expected 2 candidates (c-auto2 & c-legacy-def), got %+v", cands)
	}
	if c := byID[pAuto2.ID]; c.AutoTitleCount != 2 || c.NameSource != NameSourceAuto {
		t.Fatalf("pAuto2 candidate = %+v", c)
	}
	if c := byID[pLegDef.ID]; c.AutoTitleCount != 0 || c.NameSource != NameSourceDefault {
		t.Fatalf("pLegDef candidate = %+v", c)
	}
	if e.m.AutoRename(pLegMan.ID, "c-legacy-man", "不应覆盖", 1) {
		t.Fatal("legacy manual record must not be overwritten by AutoRename")
	}
}

func TestOnConvAdoptsExistingHistoryRecord(t *testing.T) {
	e := newEnv(t)
	if err := e.hist.Upsert(history.Record{
		Key:    "c-manual",
		ConvID: "c-manual",
		Name:   "手动老对话",
		Dir:    `D:\project\repo`,
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.hist.Upsert(history.Record{
		Key:            "c-auto",
		ConvID:         "c-auto",
		Name:           "自动老标题",
		NameSource:     string(NameSourceAuto),
		AutoTitleCount: 2,
		Dir:            `D:\project\repo`,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Fresh unnamed pane resumes legacy manual conversation via terminal -> adopts & locks manual name.
	p1 := e.create(`D:\project\repo`, ModeAgy)
	e.conv(p1.ID, "c-manual")
	if rec, ok := e.hist.Get("c-manual"); !ok || rec.Name != "手动老对话" || rec.NameSource != string(NameSourceManual) {
		t.Fatalf("c-manual history overwritten: %+v ok=%v", rec, ok)
	}
	if e.m.AutoRename(p1.ID, "c-manual", "不应覆盖", 1) {
		t.Fatal("c-manual must remain locked as manual")
	}

	// 2. Fresh unnamed pane resumes auto-titled conversation -> adopts auto title & count=2.
	p2 := e.create(`D:\project\repo`, ModeAgy)
	e.conv(p2.ID, "c-auto")
	cands := e.m.AutoTitleCandidates()
	if len(cands) != 1 || cands[0].PaneID != p2.ID || cands[0].AutoTitleCount != 2 || cands[0].NameSource != NameSourceAuto {
		t.Fatalf("candidates after adopting c-auto = %+v", cands)
	}
	// Switching p2 from c-auto to brand new c-new (/new) archives c-auto and resets p2 to default dir name.
	e.conv(p2.ID, "c-new")
	if rec, ok := e.hist.Get("c-auto"); !ok || rec.Name != "自动老标题" || rec.NameSource != string(NameSourceAuto) || rec.AutoTitleCount != 2 {
		t.Fatalf("archived c-auto corrupted: %+v ok=%v", rec, ok)
	}
	cands = e.m.AutoTitleCandidates()
	if len(cands) != 1 || cands[0].PaneID != p2.ID || cands[0].ConvID != "c-new" || cands[0].AutoTitleCount != 0 || cands[0].NameSource != NameSourceDefault {
		t.Fatalf("candidates after /new = %+v", cands)
	}
	if rec, ok := e.hist.Get("c-new"); !ok || rec.Name == "自动老标题" || rec.NameSource != string(NameSourceDefault) || rec.AutoTitleCount != 0 {
		t.Fatalf("c-new should reset to default name: %+v ok=%v", rec, ok)
	}

	// 3. Fresh pane manually named BEFORE binding c-auto keeps manual name; binding c-manual adopts saved manual name.
	p3 := e.create(`D:\project\repo`, ModeAgy)
	if err := e.m.Rename(p3.ID, "提前命名"); err != nil {
		t.Fatal(err)
	}
	e.conv(p3.ID, "c-auto")
	if rec, ok := e.hist.Get("c-auto"); !ok || rec.Name != "提前命名" || rec.NameSource != string(NameSourceManual) {
		t.Fatalf("pre-named pane binding c-auto = %+v ok=%v", rec, ok)
	}

	p4 := e.create(`D:\project\repo`, ModeAgy)
	if err := e.m.Rename(p4.ID, "临时名称"); err != nil {
		t.Fatal(err)
	}
	e.conv(p4.ID, "c-manual")
	if rec, ok := e.hist.Get("c-manual"); !ok || rec.Name != "手动老对话" || rec.NameSource != string(NameSourceManual) {
		t.Fatalf("existing manual record must win on terminal resume: %+v ok=%v", rec, ok)
	}

	e.ev.mu.Lock()
	renames := append([]renamedEvent(nil), e.ev.renames...)
	e.ev.mu.Unlock()
	sawP1, sawP2Auto, sawP2New, sawP4 := false, false, false, false
	for _, ev := range renames {
		if ev.id == p1.ID && ev.name == "手动老对话" {
			sawP1 = true
		}
		if ev.id == p2.ID && ev.name == "自动老标题" {
			sawP2Auto = true
		}
		if ev.id == p2.ID && ev.name != "自动老标题" {
			sawP2New = true
		}
		if ev.id == p4.ID && ev.name == "手动老对话" {
			sawP4 = true
		}
	}
	if !sawP1 || !sawP2Auto || !sawP2New || !sawP4 {
		t.Fatalf("missing expected Renamed events: sawP1=%v sawP2Auto=%v sawP2New=%v sawP4=%v all=%+v", sawP1, sawP2Auto, sawP2New, sawP4, renames)
	}
}

func TestRenameEmitsRenamedAndSerializesWithAutoRename(t *testing.T) {
	e := newEnv(t)
	a := e.create(`D:\project\repo`, ModeAgy)
	e.conv(a.ID, "c-race")

	if !e.m.AutoRename(a.ID, "c-race", "自动标题", 1) {
		t.Fatal("AutoRename failed")
	}
	if err := e.m.Rename(a.ID, "手工标题"); err != nil {
		t.Fatal(err)
	}
	e.ev.mu.Lock()
	renames := append([]renamedEvent(nil), e.ev.renames...)
	e.ev.mu.Unlock()
	if len(renames) < 2 || renames[len(renames)-1] != (renamedEvent{id: a.ID, name: "手工标题"}) {
		t.Fatalf("Rename must emit authoritative Renamed event last, got %+v", renames)
	}

	// Stress concurrent AutoRename vs Rename: final persisted history and last Renamed event must match manual name.
	for i := range 20 {
		p := e.create(`D:\project\repo`, ModeAgy)
		cid := "c-stress-" + strconv.Itoa(i)
		e.conv(p.ID, cid)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			e.m.AutoRename(p.ID, cid, "自动标题", 1)
		}()
		go func() {
			defer wg.Done()
			_ = e.m.Rename(p.ID, "最终手动名")
		}()
		wg.Wait()

		rec, ok := e.hist.Get(cid)
		if !ok || rec.Name != "最终手动名" || rec.NameSource != string(NameSourceManual) {
			t.Fatalf("iter %d: manual name lost in history: %+v ok=%v", i, rec, ok)
		}
		e.ev.mu.Lock()
		var lastForPane string
		for _, ev := range e.ev.renames {
			if ev.id == p.ID {
				lastForPane = ev.name
			}
		}
		e.ev.mu.Unlock()
		if lastForPane != "最终手动名" {
			t.Fatalf("iter %d: last Renamed event = %q, want %q", i, lastForPane, "最终手动名")
		}
	}
}

func TestAutoRenameRejectedDuringRestartAndChangeDirRespectsConcurrentRename(t *testing.T) {
	e := newEnv(t)
	e.mu.Lock()
	e.killBlock = make(chan struct{})
	e.mu.Unlock()

	a := e.create(`D:\project\oldRepo`, ModeAgy)
	e.conv(a.ID, "c-restart")

	type dirRes struct {
		info    Info
		changed bool
		err     error
	}
	done := make(chan dirRes, 1)
	go func() {
		info, ch, err := e.m.ChangeDir(a.ID, `D:\project\newRepo`, 80, 24)
		done <- dirRes{info: info, changed: ch, err: err}
	}()

	// Wait until pane enters restarting state.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		e.m.mu.Lock()
		restarting := e.m.panes[a.ID].restarting
		e.m.mu.Unlock()
		if restarting {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// AutoRename must be rejected while pane is restarting.
	if e.m.AutoRename(a.ID, "c-restart", "重启中自动标题", 1) {
		t.Fatal("AutoRename must be rejected while pane is restarting")
	}

	// User manually renames the pane during the ChangeDir restart window -> ChangeDir must NOT clobber it!
	if err := e.m.Rename(a.ID, "重启中手动命名"); err != nil {
		t.Fatal(err)
	}

	close(e.killBlock)
	res := <-done
	if res.err != nil || !res.changed {
		t.Fatalf("ChangeDir failed: %+v", res)
	}
	if res.info.Name != "重启中手动命名" {
		t.Fatalf("ChangeDir clobbered concurrent manual rename: got %q, want %q", res.info.Name, "重启中手动命名")
	}
	if rec, ok := e.hist.Get("c-restart"); !ok || rec.Name != "重启中手动命名" || rec.NameSource != string(NameSourceManual) {
		t.Fatalf("history after concurrent rename during ChangeDir = %+v ok=%v", rec, ok)
	}
}

func TestPermissionPolicyLifecycleAndEnv(t *testing.T) {
	e := newEnv(t)
	a := e.create(`D:\project\repo`, ModeAgy)
	e.conv(a.ID, "c-perm")
	if a.PermissionPolicy != string(perm.PolicyAuto) {
		t.Fatalf("default agy permissionPolicy = %q, want auto", a.PermissionPolicy)
	}

	// Verify WSLENV and SUPERTER_PERM_DIR propagated to PTY env, and initial cmd has no skip flag.
	e.mu.Lock()
	startEnv := e.starts[0].Env
	initCmd := e.starts[0].CmdLine
	e.mu.Unlock()
	if strings.Contains(initCmd, "--dangerously-skip-permissions") {
		t.Fatalf("initial auto cmd should not contain skip flag: %q", initCmd)
	}
	if v, ok := envGet(startEnv, "SUPERTER_PERM_DIR"); !ok || v != e.m.d.LogDirWSL {
		t.Fatalf("SUPERTER_PERM_DIR = %q (ok=%v), want %q", v, ok, e.m.d.LogDirWSL)
	}
	if v, ok := envGet(startEnv, "WSLENV"); !ok || !strings.Contains(v, "SUPERTER_PANE_ID") || !strings.Contains(v, "SUPERTER_PERM_DIR") || !strings.Contains(v, "PYTHONUNBUFFERED") {
		t.Fatalf("WSLENV = %q (ok=%v), want SUPERTER_PANE_ID, SUPERTER_PERM_DIR and PYTHONUNBUFFERED", v, ok)
	}
	if v, ok := envGet(startEnv, "PYTHONUNBUFFERED"); !ok || v != "1" {
		t.Fatalf("PYTHONUNBUFFERED = %q (ok=%v), want 1", v, ok)
	}

	// Initial .perm file contains auto.
	raw, err := os.ReadFile(perm.FilePathWin(e.m.d.DataDir, a.ID))
	if err != nil {
		t.Fatalf("read initial perm file: %v", err)
	}
	if strings.TrimSpace(string(raw)) != string(perm.PolicyAuto) {
		t.Fatalf("initial perm file = %q, want auto", string(raw))
	}

	// Switching between auto/ask/deny applies hot without restarting PTY.
	res, err := e.m.SetPermissionPolicy(a.ID, "ask", 80, 24)
	if err != nil || res.Policy != string(perm.PolicyAsk) || res.Restarted {
		t.Fatalf("SetPermissionPolicy(ask) = (%+v, %v), want hot switch", res, err)
	}
	res, err = e.m.SetPermissionPolicy(a.ID, "deny", 80, 24)
	if err != nil || res.Policy != string(perm.PolicyDeny) || res.Restarted {
		t.Fatalf("SetPermissionPolicy(deny) = (%+v, %v), want hot switch", res, err)
	}
	e.mu.Lock()
	if len(e.starts) != 1 {
		t.Fatalf("hot policy switch restarted PTY: starts=%d", len(e.starts))
	}
	e.mu.Unlock()

	// Entering allow_all restarts in-place with -r <convID> --dangerously-skip-permissions.
	res, err = e.m.SetPermissionPolicy(a.ID, "allow_all", 90, 30)
	if err != nil || res.Policy != string(perm.PolicyAllowAll) || !res.Restarted {
		t.Fatalf("SetPermissionPolicy(allow_all) = (%+v, %v), want restarted=true", res, err)
	}
	raw, _ = os.ReadFile(perm.FilePathWin(e.m.d.DataDir, a.ID))
	if strings.TrimSpace(string(raw)) != string(perm.PolicyAllowAll) {
		t.Fatalf("updated perm file = %q, want allow_all", string(raw))
	}
	e.mu.Lock()
	if len(e.starts) != 2 {
		t.Fatalf("expected 2 starts after allow_all, got %d", len(e.starts))
	}
	allowCmd := e.starts[1].CmdLine
	e.mu.Unlock()
	if !strings.Contains(allowCmd, "agy -r c-perm --dangerously-skip-permissions") {
		t.Fatalf("allow_all cmd = %q, want -r c-perm --dangerously-skip-permissions", allowCmd)
	}

	// Repeating allow_all is a no-op without restarting.
	res, err = e.m.SetPermissionPolicy(a.ID, "allow_all", 90, 30)
	if err != nil || res.Policy != string(perm.PolicyAllowAll) || res.Restarted {
		t.Fatalf("repeat allow_all = (%+v, %v), want restarted=false", res, err)
	}

	// Invalid policy rejected.
	if _, err := e.m.SetPermissionPolicy(a.ID, "bogus", 80, 24); err == nil {
		t.Fatal("expected error for invalid policy")
	}

	// Preserved across ChangeDir restart, still passing --dangerously-skip-permissions.
	changedInfo, changed, err := e.m.ChangeDir(a.ID, `D:\project\repo2`, 80, 24)
	if err != nil || !changed {
		t.Fatalf("ChangeDir failed: changed=%v err=%v", changed, err)
	}
	if changedInfo.PermissionPolicy != string(perm.PolicyAllowAll) {
		t.Fatalf("PermissionPolicy lost after ChangeDir: %q", changedInfo.PermissionPolicy)
	}
	e.mu.Lock()
	dirCmd := e.starts[len(e.starts)-1].CmdLine
	e.mu.Unlock()
	if !strings.Contains(dirCmd, "--dangerously-skip-permissions") {
		t.Fatalf("ChangeDir cmd lost skip flag: %q", dirCmd)
	}

	// Leaving allow_all back to auto restarts in-place and drops --dangerously-skip-permissions.
	res, err = e.m.SetPermissionPolicy(a.ID, "auto", 80, 24)
	if err != nil || res.Policy != string(perm.PolicyAuto) || !res.Restarted {
		t.Fatalf("SetPermissionPolicy(auto) from allow_all = (%+v, %v), want restarted=true", res, err)
	}
	e.mu.Lock()
	backCmd := e.starts[len(e.starts)-1].CmdLine
	e.mu.Unlock()
	if strings.Contains(backCmd, "--dangerously-skip-permissions") || !strings.Contains(backCmd, "agy -r c-perm") {
		t.Fatalf("auto cmd after leaving allow_all = %q, want -r c-perm without skip flag", backCmd)
	}

	// Plain pane has empty policy and rejects SetPermissionPolicy.
	plain := e.create(`D:\project\repo`, ModePlain)
	if plain.PermissionPolicy != "" {
		t.Fatalf("plain permissionPolicy = %q, want empty", plain.PermissionPolicy)
	}
	if _, err := e.m.SetPermissionPolicy(plain.ID, "deny", 80, 24); !errors.Is(err, ErrNotAgyPane) {
		t.Fatalf("plain SetPermissionPolicy err = %v, want ErrNotAgyPane", err)
	}

	// Closing pane cleans up .perm file.
	if err := e.m.Close(a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(perm.FilePathWin(e.m.d.DataDir, a.ID)); !os.IsNotExist(err) {
		t.Fatalf("expected .perm file removed on close, err=%v", err)
	}
}

func TestBashEnvAndPythonUnbufferedInjection(t *testing.T) {
	e := newEnv(t)
	e.m.d.BashEnvWSL = "/mnt/c/data/shim/wsl-bash-env.sh"
	e.create(`D:\project\repo`, ModeAgy)
	gotEnv := e.lastStart().Env
	if v, ok := envGet(gotEnv, "BASH_ENV"); !ok || v != "/mnt/c/data/shim/wsl-bash-env.sh" {
		t.Fatalf("BASH_ENV = %q (ok=%v), want /mnt/c/data/shim/wsl-bash-env.sh", v, ok)
	}
	if v, ok := envGet(gotEnv, "PYTHONUNBUFFERED"); !ok || v != "1" {
		t.Fatalf("PYTHONUNBUFFERED = %q (ok=%v), want 1", v, ok)
	}
	if v, ok := envGet(gotEnv, "WSLENV"); !ok || !strings.Contains(v, "BASH_ENV") || !strings.Contains(v, "PYTHONUNBUFFERED") {
		t.Fatalf("WSLENV = %q (ok=%v), want BASH_ENV and PYTHONUNBUFFERED", v, ok)
	}

	// Preserve existing user BASH_ENV and PYTHONUNBUFFERED when already set in BaseEnv.
	e.m.d.BaseEnv = append(e.m.d.BaseEnv, "BASH_ENV=/custom/env.sh", "PYTHONUNBUFFERED=0")
	e.create(`D:\project\repo`, ModeAgy)
	gotEnv2 := e.lastStart().Env
	if v, _ := envGet(gotEnv2, "BASH_ENV"); v != "/custom/env.sh" {
		t.Fatalf("user BASH_ENV overwritten: %q", v)
	}
	if v, _ := envGet(gotEnv2, "PYTHONUNBUFFERED"); v != "0" {
		t.Fatalf("user PYTHONUNBUFFERED overwritten: %q", v)
	}
}
