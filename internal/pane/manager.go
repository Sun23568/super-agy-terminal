package pane

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"superter/internal/convlog"
	"superter/internal/history"
	"superter/internal/naming"
	"superter/internal/palette"
	"superter/internal/paths"
	"superter/internal/perm"
	"superter/internal/pty"
	"superter/internal/shim"
	"superter/internal/state"
)

type Mode string

const (
	ModeAgy    Mode = "agy"
	ModePlain  Mode = "plain"
	ModeResume Mode = "resume"
)

type AgyState string

const (
	AgyStateNone     AgyState = ""
	AgyStateStarting AgyState = "starting"
	AgyStateRunning  AgyState = "running"
	AgyStateExited   AgyState = "exited"
)

type NameSource string

const (
	NameSourceDefault NameSource = "default"
	NameSourceAuto    NameSource = "auto"
	NameSourceManual  NameSource = "manual"
)

const MaxAutoTitleTurns = 3

type AutoTitleCandidate struct {
	PaneID         string
	ConvID         string
	AutoTitleCount int
	NameSource     NameSource
}

var (
	ErrNotFound   = errors.New("not found")
	ErrNoSuchPane = errors.New("no such pane")
	ErrRestarting = errors.New("pane is restarting")
	ErrAgyRunning = errors.New("agy is still running")
	ErrNotAgyPane = errors.New("pane is not an agy pane")
)

type Info struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Color            string `json:"color"`
	Dir              string `json:"dir"`
	ConvID           string `json:"convId"`
	Mode             string `json:"mode"`
	PermissionPolicy string `json:"permissionPolicy,omitempty"`
}

type PermissionPolicyResult struct {
	Policy    string `json:"policy"`
	Restarted bool   `json:"restarted"`
}

type Events interface {
	Data(id string, data []byte)
	Exit(id string)
	Conv(id, convID string)
	Restarted(info Info, reason string)
	AgyState(id string, state AgyState)
	Renamed(id, name string)
	PermissionPolicy(id, policy string)
}

type Deps struct {
	Start        pty.Starter
	History      *history.Store
	Events       Events
	Now          func() time.Time
	KillInWSL    func(logPathWSL string) error
	HasWSL       func(pid uint32) (alive bool, ok bool)
	Follow       func(ctx context.Context, path string, onChange func(string))
	CmdExe       string
	BaseEnv      []string
	ShimDir      string
	DataDir      string
	LogDirWSL    string
	BashEnvWSL   string
	HistoryJSONL string
	CtrlCWait    time.Duration
}

type pane struct {
	info           Info
	mode           Mode
	key            string // history key carried over from a restored record without conversation
	createdAt      time.Time
	nameSource     NameSource
	autoTitleCount int
	sess           pty.Session
	sessGen        uint64
	restarting     bool
	agyState       AgyState
	missedProcs    int
	cancel         context.CancelFunc
	followDone     chan struct{}
	closeOnce      sync.Once
	closing        bool // set under Manager.mu once finish starts; pane is no longer addressable
}

type Manager struct {
	d         Deps
	startMu   sync.Mutex // serializes Create/Restore/ChangeDir/Resume so names, colors and open-conversation checks stay consistent
	persistMu sync.Mutex // serializes History.Upsert + Events.Renamed/Conv ordering across concurrent Rename/AutoRename/onConv/restart
	mu        sync.Mutex
	panes     map[string]*pane
	order     []string
	conv      map[string]string // convID -> paneID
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
	return m.start(info, mode, "", NameSourceDefault, 0, cols, rows)
}

func (m *Manager) Restore(key string, cols, rows int) (Info, bool, error) {
	m.startMu.Lock()
	defer m.startMu.Unlock()
	rec, ok := m.d.History.Get(key)
	if !ok {
		return Info{}, false, ErrNotFound
	}
	m.mu.Lock()
	var openPane *pane
	var openID string
	var openPID uint32
	var openState AgyState
	var openMode string
	var openInfo Info
	if rec.ConvID != "" {
		if id, open := m.conv[rec.ConvID]; open {
			openPane = m.panes[id]
			openID = id
			openInfo = openPane.info
			openState = openPane.agyState
			openMode = openPane.info.Mode
			if openPane.sess != nil {
				openPID = uint32(openPane.sess.PID())
			}
		}
	}
	_, paneAlive := m.panes[rec.PaneID]
	m.mu.Unlock()
	if openPane != nil {
		if openMode == string(ModeAgy) && !m.isAgyAliveNow(openID, openPID, openState) {
			resumed, err := m.restartLocked(openID, "", true, cols, rows, "resume")
			if err != nil {
				return Info{}, true, err
			}
			return resumed, true, nil
		}
		return openInfo, true, nil
	}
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
	nameSource, autoTitleCount := resolveHistoryNaming(rec)
	got, err := m.start(info, mode, carry, nameSource, autoTitleCount, cols, rows)
	if err == nil && mode == ModeResume && strings.TrimSpace(got.ConvID) != "" {
		m.persistMu.Lock()
		m.mu.Lock()
		var updated *history.Record
		if p, ok := m.panes[got.ID]; ok {
			r := m.record(p, got.ConvID, got.ConvID)
			updated = &r
		}
		m.mu.Unlock()
		if updated != nil && m.d.History != nil {
			m.d.History.Upsert(*updated)
		}
		m.persistMu.Unlock()
	}
	return got, false, err
}

func (m *Manager) buildCmd(mode Mode, convID string, policy perm.Policy) string {
	cmd := m.d.CmdExe
	switch mode {
	case ModeAgy:
		cmd += " /k agy"
		if policy == perm.PolicyAllowAll {
			cmd += " --dangerously-skip-permissions"
		}
	case ModeResume:
		cmd += " /k agy -r " + convID
		if policy == perm.PolicyAllowAll {
			cmd += " --dangerously-skip-permissions"
		}
	}
	return cmd
}

func (m *Manager) start(info Info, mode Mode, carryKey string, nameSource NameSource, autoTitleCount int, cols, rows int) (Info, error) {
	info.ID = newID()
	agyState := AgyStateNone
	if mode == ModeAgy || mode == ModeResume {
		info.Mode = string(ModeAgy)
		info.PermissionPolicy = string(perm.PolicyAuto)
		agyState = AgyStateStarting
		_ = perm.WritePanePolicy(m.d.DataDir, info.ID, perm.PolicyAuto)
	} else {
		info.Mode = string(ModePlain)
		info.PermissionPolicy = ""
		perm.RemovePanePolicy(m.d.DataDir, info.ID)
	}
	if nameSource == "" {
		nameSource = NameSourceDefault
	}
	os.Remove(shim.StatePathWin(m.d.DataDir, info.ID))
	startPolicy, _ := perm.Normalize(info.PermissionPolicy)
	cmd := m.buildCmd(mode, info.ConvID, startPolicy)
	sess, err := m.d.Start(pty.Options{CmdLine: cmd, Dir: info.Dir, Env: m.env(info.ID), Cols: cols, Rows: rows})
	if err != nil {
		return Info{}, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &pane{
		info:           info,
		mode:           mode,
		key:            carryKey,
		createdAt:      m.d.Now(),
		nameSource:     nameSource,
		autoTitleCount: autoTitleCount,
		sess:           sess,
		sessGen:        1,
		agyState:       agyState,
		cancel:         cancel,
		followDone:     make(chan struct{}),
	}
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
	m.attachSessionIO(p, sess, 1)
	return info, nil
}

func (m *Manager) attachSessionIO(p *pane, sess pty.Session, gen uint64) {
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := sess.Read(buf)
			if n > 0 && m.d.Events != nil {
				m.mu.Lock()
				active := !p.closing && p.sessGen == gen
				m.mu.Unlock()
				if active {
					m.d.Events.Data(p.info.ID, append([]byte(nil), buf[:n]...))
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		sess.Wait()
		m.mu.Lock()
		shouldFinish := !p.closing && !p.restarting && p.sessGen == gen
		m.mu.Unlock()
		if shouldFinish {
			p.closeOnce.Do(func() { m.finish(p) })
		}
	}()
}

func (m *Manager) env(id string) []string {
	out := make([]string, 0, len(m.d.BaseEnv)+7)
	seenPath := false
	seenBashEnv := false
	seenPyUnbuf := false
	existingWSLENV := ""
	for _, kv := range m.d.BaseEnv {
		i := strings.IndexByte(kv, '=')
		if i > 0 && strings.EqualFold(kv[:i], "PATH") {
			kv = kv[:i+1] + m.d.ShimDir + ";" + kv[i+1:]
			seenPath = true
		}
		if i > 0 && strings.EqualFold(kv[:i], "WSLENV") {
			existingWSLENV = kv[i+1:]
			continue
		}
		if i > 0 && strings.EqualFold(kv[:i], "BASH_ENV") {
			seenBashEnv = true
		}
		if i > 0 && strings.EqualFold(kv[:i], "PYTHONUNBUFFERED") {
			seenPyUnbuf = true
		}
		if i > 0 && (strings.EqualFold(kv[:i], "SUPERTER_PANE_ID") ||
			strings.EqualFold(kv[:i], "SUPERTER_STATE_FILE") ||
			strings.EqualFold(kv[:i], "SUPERTER_PERM_DIR")) {
			continue
		}
		out = append(out, kv)
	}
	if !seenPath {
		out = append(out, "PATH="+m.d.ShimDir)
	}
	wslKeys := []string{"SUPERTER_PANE_ID", "SUPERTER_PERM_DIR", "PYTHONUNBUFFERED"}
	if m.d.BashEnvWSL != "" && !seenBashEnv {
		out = append(out, "BASH_ENV="+m.d.BashEnvWSL)
		wslKeys = append(wslKeys, "BASH_ENV")
	}
	if !seenPyUnbuf {
		out = append(out, "PYTHONUNBUFFERED=1")
	}
	wslEnv := perm.MergeWSLENV(existingWSLENV, wslKeys...)
	return append(out,
		"SUPERTER_PANE_ID="+id,
		"SUPERTER_STATE_FILE="+shim.StatePathWin(m.d.DataDir, id),
		"SUPERTER_PERM_DIR="+m.d.LogDirWSL,
		"WSLENV="+wslEnv,
	)
}

func (m *Manager) onConv(p *pane, id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	var existing history.Record
	var hasExisting bool
	if m.d.History != nil {
		existing, hasExisting = m.d.History.Get(id)
	}
	m.persistMu.Lock()
	defer m.persistMu.Unlock()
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
	prevName := p.info.Name
	if hasExisting {
		existSrc, existCount := resolveHistoryNaming(existing)
		switch existSrc {
		case NameSourceManual:
			if strings.TrimSpace(existing.Name) != "" {
				p.info.Name = existing.Name
			}
			p.nameSource = NameSourceManual
			p.autoTitleCount = existCount
		case NameSourceAuto:
			if !(old == "" && p.nameSource == NameSourceManual) {
				if strings.TrimSpace(existing.Name) != "" {
					p.info.Name = existing.Name
				}
				p.nameSource = NameSourceAuto
				p.autoTitleCount = existCount
			}
		case NameSourceDefault:
			if old != "" && p.nameSource == NameSourceAuto {
				p.info.Name = m.defaultNameLocked(p.info.ID, p.info.Dir)
				p.nameSource = NameSourceDefault
				p.autoTitleCount = 0
			}
		}
	} else if old != "" && p.nameSource != NameSourceManual {
		p.info.Name = m.defaultNameLocked(p.info.ID, p.info.Dir)
		p.nameSource = NameSourceDefault
		p.autoTitleCount = 0
	}
	newName := p.info.Name
	renamed := newName != prevName
	p.info.ConvID = id
	p.key = ""
	m.conv[id] = p.info.ID
	current := m.record(p, id, id)
	m.mu.Unlock()
	if m.d.History != nil {
		if archive != nil {
			m.d.History.Upsert(*archive)
		}
		m.d.History.Upsert(current)
	}
	if m.d.Events != nil {
		m.d.Events.Conv(p.info.ID, id)
		if renamed {
			m.d.Events.Renamed(p.info.ID, newName)
		}
	}
}

// defaultNameLocked returns naming.DefaultName excluding paneID's own name; caller holds m.mu.
func (m *Manager) defaultNameLocked(paneID, dir string) string {
	var taken []string
	for pidKey, other := range m.panes {
		if pidKey != paneID {
			taken = append(taken, other.info.Name)
		}
	}
	return naming.DefaultName(dir, taken)
}

// record builds a history record; caller holds m.mu.
func (m *Manager) record(p *pane, key, convID string) history.Record {
	return history.Record{
		Key: key, ConvID: convID, Name: p.info.Name,
		NameSource: string(p.nameSource), AutoTitleCount: p.autoTitleCount,
		Color: p.info.Color, Dir: p.info.Dir,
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
	m.mu.Lock()
	p, ok := m.panes[id]
	if !ok || p.closing {
		m.mu.Unlock()
		return ErrNoSuchPane
	}
	if p.restarting || p.sess == nil {
		m.mu.Unlock()
		return ErrRestarting
	}
	sess := p.sess
	m.mu.Unlock()
	_, err := sess.Write(data)
	return err
}

func (m *Manager) Resize(id string, cols, rows int) error {
	m.mu.Lock()
	p, ok := m.panes[id]
	if !ok || p.closing {
		m.mu.Unlock()
		return ErrNoSuchPane
	}
	if p.restarting || p.sess == nil {
		m.mu.Unlock()
		return nil
	}
	sess := p.sess
	m.mu.Unlock()
	return sess.Resize(cols, rows)
}

func (m *Manager) Rename(id, name string) error {
	name = strings.TrimSpace(name)
	m.persistMu.Lock()
	defer m.persistMu.Unlock()
	m.mu.Lock()
	p, ok := m.panes[id]
	if !ok {
		m.mu.Unlock()
		return ErrNoSuchPane
	}
	var updated *history.Record
	emitRename := false
	if name != "" {
		if name != p.info.Name {
			p.nameSource = NameSourceManual
		}
		p.info.Name = name
		emitRename = true
		if convID := strings.TrimSpace(p.info.ConvID); convID != "" {
			r := m.record(p, convID, convID)
			updated = &r
		}
	}
	m.mu.Unlock()
	if updated != nil && m.d.History != nil {
		m.d.History.Upsert(*updated)
	}
	if emitRename && m.d.Events != nil {
		m.d.Events.Renamed(id, name)
	}
	return nil
}

// AutoTitleCandidates returns open agy panes eligible for automatic title generation or refinement.
func (m *Manager) AutoTitleCandidates() []AutoTitleCandidate {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]AutoTitleCandidate, 0, len(m.order))
	for _, id := range m.order {
		p := m.panes[id]
		if p == nil || p.closing || p.restarting || p.info.Mode != string(ModeAgy) {
			continue
		}
		convID := strings.TrimSpace(p.info.ConvID)
		if convID == "" || p.nameSource == NameSourceManual || p.autoTitleCount >= MaxAutoTitleTurns {
			continue
		}
		out = append(out, AutoTitleCandidate{
			PaneID:         p.info.ID,
			ConvID:         convID,
			AutoTitleCount: p.autoTitleCount,
			NameSource:     p.nameSource,
		})
	}
	return out
}

// AutoRename applies an auto-summarized title when the pane still points to convID,
// is not restarting or manually named, and turnCount strictly advances autoTitleCount within [1, MaxAutoTitleTurns].
func (m *Manager) AutoRename(id, convID, title string, turnCount int) bool {
	convID = strings.TrimSpace(convID)
	title = strings.TrimSpace(title)
	if convID == "" || title == "" || turnCount < 1 || turnCount > MaxAutoTitleTurns {
		return false
	}
	m.persistMu.Lock()
	defer m.persistMu.Unlock()
	m.mu.Lock()
	p, ok := m.panes[id]
	if !ok || p.closing || p.restarting || p.info.Mode != string(ModeAgy) ||
		strings.TrimSpace(p.info.ConvID) != convID ||
		p.nameSource == NameSourceManual ||
		turnCount <= p.autoTitleCount {
		m.mu.Unlock()
		return false
	}
	p.info.Name = title
	p.nameSource = NameSourceAuto
	p.autoTitleCount = turnCount
	rec := m.record(p, convID, convID)
	m.mu.Unlock()

	if m.d.History != nil {
		m.d.History.Upsert(rec)
	}
	if m.d.Events != nil {
		m.d.Events.Renamed(id, title)
	}
	return true
}

func (m *Manager) SetColor(id, color string) error {
	m.persistMu.Lock()
	defer m.persistMu.Unlock()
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
	if updated != nil && m.d.History != nil {
		m.d.History.Upsert(*updated)
	}
	return nil
}

// SetPermissionPolicy updates an open agy pane's permission policy.
// Switching between auto/ask/deny applies immediately via PreToolUse hook;
// entering or leaving allow_all restarts agy in-place to toggle --dangerously-skip-permissions.
func (m *Manager) SetPermissionPolicy(id, rawPolicy string, cols, rows int) (PermissionPolicyResult, error) {
	policy, err := perm.Normalize(rawPolicy)
	if err != nil {
		return PermissionPolicyResult{}, err
	}

	m.startMu.Lock()
	defer m.startMu.Unlock()

	m.mu.Lock()
	p, ok := m.panes[id]
	if !ok || p.closing {
		m.mu.Unlock()
		return PermissionPolicyResult{}, ErrNoSuchPane
	}
	if p.restarting {
		m.mu.Unlock()
		return PermissionPolicyResult{}, ErrRestarting
	}
	if p.info.Mode != string(ModeAgy) {
		m.mu.Unlock()
		return PermissionPolicyResult{}, ErrNotAgyPane
	}
	prev, prevErr := perm.Normalize(p.info.PermissionPolicy)
	if prevErr != nil {
		prev = perm.PolicyAuto
	}
	m.mu.Unlock()

	if prev == policy {
		return PermissionPolicyResult{Policy: string(policy), Restarted: false}, nil
	}

	if err := perm.WritePanePolicy(m.d.DataDir, id, policy); err != nil {
		return PermissionPolicyResult{}, err
	}

	m.mu.Lock()
	p, ok = m.panes[id]
	if !ok || p.closing {
		m.mu.Unlock()
		perm.RemovePanePolicy(m.d.DataDir, id)
		return PermissionPolicyResult{}, ErrNoSuchPane
	}
	p.info.PermissionPolicy = string(policy)
	m.mu.Unlock()

	needsRestart := prev == perm.PolicyAllowAll || policy == perm.PolicyAllowAll
	if needsRestart {
		if _, err := m.restartLocked(id, "", true, cols, rows, "permission"); err != nil {
			return PermissionPolicyResult{}, err
		}
	}

	if m.d.Events != nil {
		m.d.Events.PermissionPolicy(id, string(policy))
	}
	return PermissionPolicyResult{Policy: string(policy), Restarted: needsRestart}, nil
}

func (m *Manager) Close(id string) error {
	p, err := m.get(id)
	if err != nil {
		return err
	}
	p.closeOnce.Do(func() {
		m.mu.Lock()
		sess := p.sess
		m.mu.Unlock()
		if sess != nil {
			sess.Write([]byte{3})
			sess.Write([]byte{3})
			time.Sleep(m.d.CtrlCWait)
		}
		m.finish(p)
	})
	return nil
}

// ChangeDir switches an open pane's working directory in-place while preserving pane ID,
// layout position, color, custom name, and active agy conversation.
func (m *Manager) ChangeDir(id, newDir string, cols, rows int) (Info, bool, error) {
	m.startMu.Lock()
	defer m.startMu.Unlock()
	m.mu.Lock()
	p, ok := m.panes[id]
	if !ok || p.closing {
		m.mu.Unlock()
		return Info{}, false, ErrNoSuchPane
	}
	if p.restarting {
		m.mu.Unlock()
		return Info{}, false, ErrRestarting
	}
	curInfo := p.info
	m.mu.Unlock()

	if state.NormalizeDirKey(curInfo.Dir) == state.NormalizeDirKey(newDir) {
		return curInfo, false, nil
	}
	info, err := m.restartLocked(id, newDir, true, cols, rows, "dir")
	if err != nil {
		return Info{}, false, err
	}
	return info, true, nil
}

// Resume re-enters an agy pane's conversation in-place after agy has exited (or always when force is true).
func (m *Manager) Resume(id string, cols, rows int, force bool) (Info, error) {
	m.startMu.Lock()
	defer m.startMu.Unlock()
	m.mu.Lock()
	p, ok := m.panes[id]
	if !ok || p.closing {
		m.mu.Unlock()
		return Info{}, ErrNoSuchPane
	}
	if p.restarting {
		m.mu.Unlock()
		return Info{}, ErrRestarting
	}
	if p.info.Mode != string(ModeAgy) {
		m.mu.Unlock()
		return Info{}, ErrNotAgyPane
	}
	var pid uint32
	if p.sess != nil {
		pid = uint32(p.sess.PID())
	}
	cachedState := p.agyState
	m.mu.Unlock()

	if !force && m.isAgyAliveNow(id, pid, cachedState) {
		return Info{}, ErrAgyRunning
	}
	return m.restartLocked(id, "", true, cols, rows, "resume")
}

// UpdateAgyLiveness reconciles shim state files and Windows wsl.exe process presence for all open agy panes.
func (m *Manager) UpdateAgyLiveness(hasWSLByPID map[uint32]bool, snapshotOK bool) {
	type stateChange struct {
		id    string
		state AgyState
	}
	var changes []stateChange

	m.mu.Lock()
	for _, id := range m.order {
		p := m.panes[id]
		if p == nil || p.closing || p.restarting || p.sess == nil || p.info.Mode != string(ModeAgy) {
			continue
		}
		marker := shim.ReadState(shim.StatePathWin(m.d.DataDir, id))
		hasWSL := snapshotOK && hasWSLByPID[uint32(p.sess.PID())]

		next := p.agyState
		switch {
		case hasWSL:
			p.missedProcs = 0
			next = AgyStateRunning
		case marker == "exited":
			p.missedProcs = 0
			next = AgyStateExited
		case snapshotOK:
			if p.agyState == AgyStateRunning {
				p.missedProcs++
				if p.missedProcs >= 2 {
					p.missedProcs = 0
					next = AgyStateExited
				}
			} else if p.agyState == AgyStateStarting && marker == "running" {
				p.missedProcs++
				if p.missedProcs >= 3 {
					p.missedProcs = 0
					next = AgyStateExited
				}
			}
		case marker == "running":
			p.missedProcs = 0
			next = AgyStateRunning
		}

		if next != p.agyState {
			p.agyState = next
			if next == AgyStateRunning || next == AgyStateExited {
				changes = append(changes, stateChange{id: id, state: next})
			}
		}
	}
	m.mu.Unlock()

	if m.d.Events != nil {
		for _, ch := range changes {
			m.d.Events.AgyState(ch.id, ch.state)
		}
	}
}

func (m *Manager) isAgyAliveNow(id string, pid uint32, cachedState AgyState) bool {
	if m.d.HasWSL != nil && pid > 0 {
		if alive, ok := m.d.HasWSL(pid); ok {
			return alive
		}
	}
	if shim.ReadState(shim.StatePathWin(m.d.DataDir, id)) == "exited" {
		return false
	}
	return cachedState != AgyStateExited
}

// restartLocked replaces a pane's ConPTY in-place. Caller must hold m.startMu.
func (m *Manager) restartLocked(id, newDir string, carryConv bool, cols, rows int, reason string) (Info, error) {
	m.mu.Lock()
	p, ok := m.panes[id]
	if !ok || p.closing {
		m.mu.Unlock()
		return Info{}, ErrNoSuchPane
	}
	if p.restarting {
		m.mu.Unlock()
		return Info{}, ErrRestarting
	}
	p.restarting = true
	p.sessGen++
	oldSess := p.sess
	p.sess = nil
	oldDir := p.info.Dir
	oldConvID := strings.TrimSpace(p.info.ConvID)
	oldState := p.agyState
	paneMode := p.info.Mode
	nameSource := p.nameSource
	curName := p.info.Name
	createdAt := p.createdAt
	var oldPID uint32
	if oldSess != nil {
		oldPID = uint32(oldSess.PID())
	}
	m.mu.Unlock()

	wasAlive := paneMode == string(ModeAgy) && m.isAgyAliveNow(id, oldPID, oldState)

	// Capture any conversation ID written right before restart.
	convID := oldConvID
	if convID == "" && carryConv && paneMode == string(ModeAgy) {
		if data, err := os.ReadFile(shim.LogPathWin(m.d.DataDir, id)); err == nil && len(data) > 0 {
			var tr convlog.Tracker
			if found, _ := tr.Feed(data); strings.TrimSpace(found) != "" {
				convID = strings.TrimSpace(found)
			}
		}
		if convID == "" && m.d.HistoryJSONL != "" {
			if wsl, err := paths.WinToWSL(oldDir); err == nil {
				if found, ok := convlog.FromHistoryJSONL(m.d.HistoryJSONL, wsl, createdAt, m.d.Now()); ok {
					m.mu.Lock()
					owner, openElsewhere := m.conv[found]
					m.mu.Unlock()
					if !openElsewhere || owner == id {
						convID = found
					}
				}
			}
		}
	}

	// Stop old ConPTY and ensure no lingering agy process remains in WSL.
	if oldSess != nil {
		if wasAlive {
			oldSess.Write([]byte{3})
			oldSess.Write([]byte{3})
			time.Sleep(m.d.CtrlCWait)
		}
		oldSess.Close()
	}
	if paneMode == string(ModeAgy) && m.d.KillInWSL != nil {
		m.d.KillInWSL(shim.LogPathWSL(m.d.LogDirWSL, id))
	}
	os.Remove(shim.StatePathWin(m.d.DataDir, id))

	targetDir := oldDir
	dirChanged := false
	if newDir != "" && state.NormalizeDirKey(newDir) != state.NormalizeDirKey(oldDir) {
		targetDir = newDir
		dirChanged = true
	}

	nextName := curName
	if dirChanged && nameSource == NameSourceDefault {
		m.mu.Lock()
		nextName = m.defaultNameLocked(id, targetDir)
		m.mu.Unlock()
	}

	launchMode := ModePlain
	if paneMode == string(ModeAgy) {
		if carryConv && convID != "" {
			launchMode = ModeResume
		} else {
			launchMode = ModeAgy
		}
	}

	m.mu.Lock()
	if p.closing {
		m.mu.Unlock()
		return Info{}, ErrNoSuchPane
	}
	curPolicy := p.info.PermissionPolicy
	m.mu.Unlock()

	restartPolicy := perm.PolicyAuto
	if paneMode == string(ModeAgy) {
		if pol, err := perm.Normalize(curPolicy); err == nil {
			restartPolicy = pol
		}
		_ = perm.WritePanePolicy(m.d.DataDir, id, restartPolicy)
	}

	cmd := m.buildCmd(launchMode, convID, restartPolicy)
	newSess, err := m.d.Start(pty.Options{CmdLine: cmd, Dir: targetDir, Env: m.env(id), Cols: cols, Rows: rows})
	if err != nil {
		m.mu.Lock()
		p.restarting = false
		m.mu.Unlock()
		p.closeOnce.Do(func() { m.finish(p) })
		return Info{}, err
	}

	m.persistMu.Lock()
	m.mu.Lock()
	if p.closing {
		m.mu.Unlock()
		m.persistMu.Unlock()
		newSess.Close()
		return Info{}, ErrNoSuchPane
	}
	p.sessGen++
	gen := p.sessGen
	p.sess = newSess
	p.restarting = false
	p.mode = launchMode
	p.info.Dir = targetDir
	if dirChanged && p.nameSource == NameSourceDefault {
		p.info.Name = nextName
	}
	if convID != "" {
		p.info.ConvID = convID
		p.key = ""
		m.conv[convID] = id
	}
	if paneMode == string(ModeAgy) {
		p.agyState = AgyStateStarting
		p.missedProcs = 0
	} else {
		p.agyState = AgyStateNone
		p.missedProcs = 0
	}
	updatedInfo := p.info
	var rec *history.Record
	if convID != "" {
		r := m.record(p, convID, convID)
		rec = &r
	}
	m.mu.Unlock()

	m.attachSessionIO(p, newSess, gen)
	if rec != nil && m.d.History != nil {
		m.d.History.Upsert(*rec)
	}
	if m.d.Events != nil {
		m.d.Events.Restarted(updatedInfo, reason)
		if paneMode == string(ModeAgy) {
			m.d.Events.AgyState(id, AgyStateRunning)
		}
	}
	m.persistMu.Unlock()
	return updatedInfo, nil
}

func resolveHistoryNaming(rec history.Record) (NameSource, int) {
	switch NameSource(strings.TrimSpace(rec.NameSource)) {
	case NameSourceManual:
		cnt := rec.AutoTitleCount
		if cnt < 0 {
			cnt = 0
		}
		if cnt > MaxAutoTitleTurns {
			cnt = MaxAutoTitleTurns
		}
		return NameSourceManual, cnt
	case NameSourceAuto:
		cnt := rec.AutoTitleCount
		if cnt < 1 {
			cnt = 1
		}
		if cnt > MaxAutoTitleTurns {
			cnt = MaxAutoTitleTurns
		}
		return NameSourceAuto, cnt
	case NameSourceDefault:
		return NameSourceDefault, 0
	default:
		if isDefaultNameForDir(rec.Name, rec.Dir) {
			return NameSourceDefault, 0
		}
		return NameSourceManual, 0
	}
}

func isDefaultNameForDir(name, dir string) bool {
	base := naming.DefaultName(dir, nil)
	if name == base {
		return true
	}
	prefix := base + "-"
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	n, err := strconv.Atoi(name[len(prefix):])
	return err == nil && n >= 2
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
		if p.closing || p.restarting || p.sess == nil {
			continue
		}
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
	sess := p.sess
	p.sess = nil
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

	if sess != nil {
		sess.Close()
	}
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
		m.persistMu.Lock()
		m.mu.Lock()
		rec := m.record(p, convID, convID)
		m.mu.Unlock()
		if m.d.History != nil {
			m.d.History.Upsert(rec)
		}
		m.persistMu.Unlock()
	}
	os.Remove(shim.LogPathWin(m.d.DataDir, p.info.ID))
	os.Remove(shim.StatePathWin(m.d.DataDir, p.info.ID))
	perm.RemovePanePolicy(m.d.DataDir, p.info.ID)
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
