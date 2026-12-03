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
	"superter/internal/pty"
)

const cmdExe = `C:\Windows\System32\cmd.exe`

// ---- fakes ----

type fakeSession struct {
	mu      sync.Mutex
	written []byte
	closed  bool
	readCh  chan []byte
	exitCh  chan struct{}
	once    sync.Once
}

func newFakeSession() *fakeSession {
	return &fakeSession{readCh: make(chan []byte, 8), exitCh: make(chan struct{})}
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
func (s *fakeSession) PID() int              { return 1 }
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

type fakeEvents struct {
	mu    sync.Mutex
	exits []string
	exitC chan string
}

func (e *fakeEvents) Data(string, []byte) {}
func (e *fakeEvents) Conv(string, string) {}
func (e *fakeEvents) Exit(id string) {
	e.mu.Lock()
	e.exits = append(e.exits, id)
	e.mu.Unlock()
	e.exitC <- id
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
}

func newEnv(t *testing.T) *env {
	dir := t.TempDir()
	h, err := history.Open(filepath.Join(dir, "history.json"))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, hist: h, ev: &fakeEvents{exitC: make(chan string, 16)}, follows: map[string]func(string){},
		now: time.Date(2026, 12, 1, 21, 0, 0, 0, time.UTC), jsonl: filepath.Join(dir, "history.jsonl")}
	os.MkdirAll(filepath.Join(dir, "panes"), 0o755)
	e.m = New(Deps{
		Start: func(o pty.Options) (pty.Session, error) {
			e.mu.Lock()
			d := e.startDelay
			e.mu.Unlock()
			time.Sleep(d)
			e.mu.Lock()
			defer e.mu.Unlock()
			s := newFakeSession()
			e.starts = append(e.starts, o)
			e.sessions = append(e.sessions, s)
			return s, nil
		},
		History: h,
		Events:  e.ev,
		Now:     func() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.now },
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
