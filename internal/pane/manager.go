package pane

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"superter/internal/convlog"
	"superter/internal/history"
	"superter/internal/naming"
	"superter/internal/palette"
	"superter/internal/paths"
	"superter/internal/pty"
	"superter/internal/shim"
)

type Mode string

const (
	ModeAgy    Mode = "agy"
	ModePlain  Mode = "plain"
	ModeResume Mode = "resume"
)

var (
	ErrNotFound   = errors.New("not found")
	ErrNoSuchPane = errors.New("no such pane")
)

type Info struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Color  string `json:"color"`
	Dir    string `json:"dir"`
	ConvID string `json:"convId"`
	Mode   string `json:"mode"`
}

type Events interface {
	Data(id string, data []byte)
	Exit(id string)
	Conv(id, convID string)
}

type Deps struct {
	Start        pty.Starter
	History      *history.Store
	Events       Events
	Now          func() time.Time
	KillInWSL    func(logPathWSL string) error
	Follow       func(ctx context.Context, path string, onChange func(string))
	CmdExe       string
	BaseEnv      []string
	ShimDir      string
	DataDir      string
	LogDirWSL    string
	HistoryJSONL string
	CtrlCWait    time.Duration
}

type pane struct {
	info       Info
	mode       Mode
	key        string // history key carried over from a restored record without conversation
	createdAt  time.Time
	sess       pty.Session
	cancel     context.CancelFunc
	followDone chan struct{}
	closeOnce  sync.Once
	closing    bool // set under Manager.mu once finish starts; pane is no longer addressable
}

type Manager struct {
	d       Deps
	startMu sync.Mutex // serializes Create/Restore so names, colors and open-conversation checks stay consistent
	mu      sync.Mutex
	panes   map[string]*pane
	order   []string
	conv    map[string]string // convID -> paneID
}

func New(d Deps) *Manager {
	if d.Follow == nil {
		d.Follow = convlog.Follow
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Manager{d: d, panes: map[string]*pane{}, conv: map[string]string{}}
}

func newID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return "p" + hex.EncodeToString(b)
}

func (m *Manager) Create(dir string, mode Mode, cols, rows int) (Info, error) {
	if mode != ModePlain {
		mode = ModeAgy
	}
	m.startMu.Lock()
	defer m.startMu.Unlock()
	m.mu.Lock()
	var names, colors []string
	for _, p := range m.panes {
		names = append(names, p.info.Name)
		colors = append(colors, p.info.Color)
	}
	m.mu.Unlock()
	info := Info{Name: naming.DefaultName(dir, names), Color: palette.NextColor(colors), Dir: dir}
	return m.start(info, mode, "", cols, rows)
}

func (m *Manager) Restore(key string, cols, rows int) (Info, bool, error) {
	m.startMu.Lock()
	defer m.startMu.Unlock()
	rec, ok := m.d.History.Get(key)
	if !ok {
		return Info{}, false, ErrNotFound
	}
	m.mu.Lock()
	if rec.ConvID != "" {
		if id, open := m.conv[rec.ConvID]; open {
			info := m.panes[id].info
			m.mu.Unlock()
			return info, true, nil
		}
	}
	_, paneAlive := m.panes[rec.PaneID]
	m.mu.Unlock()
	// The pane that last ran this conversation may have left an agy behind; never touch a live pane.
	if rec.PaneID != "" && !paneAlive && m.d.KillInWSL != nil {
		m.d.KillInWSL(shim.LogPathWSL(m.d.LogDirWSL, rec.PaneID))
	}
	info := Info{Name: rec.Name, Color: rec.Color, Dir: rec.Dir, ConvID: rec.ConvID}
	if info.Color == "" {
		info.Color = palette.Colors[0]
	}
	mode, carry := ModeResume, ""
	if rec.ConvID == "" {
		mode, carry = ModePlain, rec.Key
	}
	got, err := m.start(info, mode, carry, cols, rows)
	if err == nil && mode == ModeResume && strings.TrimSpace(got.ConvID) != "" {
		m.mu.Lock()
		var updated *history.Record
		if p, ok := m.panes[got.ID]; ok {
			r := m.record(p, got.ConvID, got.ConvID)
			updated = &r
		}
		m.mu.Unlock()
		if updated != nil {
			m.d.History.Upsert(*updated)
		}
	}
	return got, false, err
}

func (m *Manager) start(info Info, mode Mode, carryKey string, cols, rows int) (Info, error) {
	info.ID = newID()
	if mode == ModeAgy || mode == ModeResume {
		info.Mode = string(ModeAgy)
	} else {
		info.Mode = string(ModePlain)
	}
	cmd := m.d.CmdExe
	switch mode {
	case ModeAgy:
		cmd += " /k agy"
	case ModeResume:
		cmd += " /k agy -r " + info.ConvID
	}
	sess, err := m.d.Start(pty.Options{CmdLine: cmd, Dir: info.Dir, Env: m.env(info.ID), Cols: cols, Rows: rows})
	if err != nil {
		return Info{}, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &pane{info: info, mode: mode, key: carryKey, createdAt: m.d.Now(), sess: sess, cancel: cancel, followDone: make(chan struct{})}
	m.mu.Lock()
	m.panes[info.ID] = p
	m.order = append(m.order, info.ID)
	if info.ConvID != "" {
		m.conv[info.ConvID] = info.ID
	}
	m.mu.Unlock()

	go func() {
		defer close(p.followDone)
		m.d.Follow(ctx, shim.LogPathWin(m.d.DataDir, info.ID), func(id string) { m.onConv(p, id) })
	}()
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := sess.Read(buf)
			if n > 0 && m.d.Events != nil {
				m.d.Events.Data(info.ID, append([]byte(nil), buf[:n]...))
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		sess.Wait()
		p.closeOnce.Do(func() { m.finish(p) })
	}()
	return info, nil
}

func (m *Manager) env(id string) []string {
	out := make([]string, 0, len(m.d.BaseEnv)+2)
	seenPath := false
	for _, kv := range m.d.BaseEnv {
		i := strings.IndexByte(kv, '=')
		if i > 0 && strings.EqualFold(kv[:i], "PATH") {
			kv = kv[:i+1] + m.d.ShimDir + ";" + kv[i+1:]
			seenPath = true
		}
		if i > 0 && strings.EqualFold(kv[:i], "SUPERTER_PANE_ID") {
			continue
		}
		out = append(out, kv)
	}
	if !seenPath {
		out = append(out, "PATH="+m.d.ShimDir)
	}
	return append(out, "SUPERTER_PANE_ID="+id)
}

func (m *Manager) onConv(p *pane, id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	m.mu.Lock()
	if p.closing {
		// finish() owns archiving now; just remember the latest ID.
		p.info.ConvID = id
		p.key = ""
		m.mu.Unlock()
		return
	}
	old := strings.TrimSpace(p.info.ConvID)
	if old == id {
		m.conv[id] = p.info.ID
		m.mu.Unlock()
		return
	}
	var archive *history.Record
	if old != "" {
		r := m.record(p, old, old)
		archive = &r
		if m.conv[old] == p.info.ID {
			delete(m.conv, old)
		}
	}
	p.info.ConvID = id
	p.key = ""
	m.conv[id] = p.info.ID
	current := m.record(p, id, id)
	m.mu.Unlock()
	if archive != nil {
		m.d.History.Upsert(*archive)
	}
	m.d.History.Upsert(current)
	if m.d.Events != nil {
		m.d.Events.Conv(p.info.ID, id)
	}
}

// record builds a history record; caller holds m.mu.
func (m *Manager) record(p *pane, key, convID string) history.Record {
	return history.Record{
		Key: key, ConvID: convID, Name: p.info.Name, Color: p.info.Color, Dir: p.info.Dir,
		PaneID: p.info.ID, CreatedAt: p.createdAt, ClosedAt: m.d.Now(),
	}
}

func (m *Manager) get(id string) (*pane, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.panes[id]
	if !ok {
		return nil, ErrNoSuchPane
	}
	return p, nil
}

// Has reports whether id is an open pane.
func (m *Manager) Has(id string) bool {
	_, err := m.get(id)
	return err == nil
}

func (m *Manager) Write(id string, data []byte) error {
	p, err := m.get(id)
	if err != nil {
		return err
	}
	_, err = p.sess.Write(data)
	return err
}

func (m *Manager) Resize(id string, cols, rows int) error {
	p, err := m.get(id)
	if err != nil {
		return err
	}
	return p.sess.Resize(cols, rows)
}

func (m *Manager) Rename(id, name string) error {
	name = strings.TrimSpace(name)
	m.mu.Lock()
	p, ok := m.panes[id]
	if !ok {
		m.mu.Unlock()
		return ErrNoSuchPane
	}
	var updated *history.Record
	if name != "" {
		p.info.Name = name
		if convID := strings.TrimSpace(p.info.ConvID); convID != "" {
			r := m.record(p, convID, convID)
			updated = &r
		}
	}
	m.mu.Unlock()
	if updated != nil {
		m.d.History.Upsert(*updated)
	}
	return nil
}

func (m *Manager) SetColor(id, color string) error {
	m.mu.Lock()
	p, ok := m.panes[id]
	if !ok {
		m.mu.Unlock()
		return ErrNoSuchPane
	}
	p.info.Color = color
	var updated *history.Record
	if convID := strings.TrimSpace(p.info.ConvID); convID != "" {
		r := m.record(p, convID, convID)
		updated = &r
	}
	m.mu.Unlock()
	if updated != nil {
		m.d.History.Upsert(*updated)
	}
	return nil
}

func (m *Manager) Close(id string) error {
	p, err := m.get(id)
	if err != nil {
		return err
	}
	p.closeOnce.Do(func() {
		p.sess.Write([]byte{3})
		p.sess.Write([]byte{3})
		time.Sleep(m.d.CtrlCWait)
		m.finish(p)
	})
	return nil
}

func (m *Manager) CloseAll() {
	var wg sync.WaitGroup
	for _, info := range m.List() {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			m.Close(id)
		}(info.ID)
	}
	wg.Wait()
}

// PIDs maps each pane's root process ID to the pane ID.
func (m *Manager) PIDs() map[uint32]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[uint32]string, len(m.panes))
	for id, p := range m.panes {
		out[uint32(p.sess.PID())] = id
	}
	return out
}

func (m *Manager) List() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Info, 0, len(m.order))
	for _, id := range m.order {
		out = append(out, m.panes[id].info)
	}
	return out
}

// finish runs once per pane: make it unaddressable, stop processes, archive to history.
func (m *Manager) finish(p *pane) {
	// Detach first so Write/Resize/Restore never touch a session whose handles are being released.
	m.mu.Lock()
	p.closing = true
	delete(m.panes, p.info.ID)
	for i, id := range m.order {
		if id == p.info.ID {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
	for c, id := range m.conv {
		if id == p.info.ID {
			delete(m.conv, c)
		}
	}
	m.mu.Unlock()

	p.sess.Close()
	p.cancel()
	<-p.followDone // final log read may still report a conversation ID
	if m.d.KillInWSL != nil {
		m.d.KillInWSL(shim.LogPathWSL(m.d.LogDirWSL, p.info.ID))
	}

	m.mu.Lock()
	convID, key := p.info.ConvID, p.key
	m.mu.Unlock()
	if convID == "" && key == "" && m.d.HistoryJSONL != "" && m.mayHaveRunAgy(p) {
		if wsl, err := paths.WinToWSL(p.info.Dir); err == nil {
			if id, ok := convlog.FromHistoryJSONL(m.d.HistoryJSONL, wsl, p.createdAt, m.d.Now()); ok {
				m.mu.Lock()
				_, openElsewhere := m.conv[id]
				m.mu.Unlock()
				if !openElsewhere {
					convID = id
				}
			}
		}
	}
	convID = strings.TrimSpace(convID)
	if convID != "" {
		m.mu.Lock()
		rec := m.record(p, convID, convID)
		m.mu.Unlock()
		m.d.History.Upsert(rec)
	}
	os.Remove(shim.LogPathWin(m.d.DataDir, p.info.ID))
	if m.d.Events != nil {
		m.d.Events.Exit(p.info.ID)
	}
}

// mayHaveRunAgy reports whether the pane could have run agy: agy panes always, plain panes only if the shim wrote a log.
func (m *Manager) mayHaveRunAgy(p *pane) bool {
	if p.mode != ModePlain {
		return true
	}
	_, err := os.Stat(shim.LogPathWin(m.d.DataDir, p.info.ID))
	return err == nil
}
