package pane

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"superter/internal/convlog"
	"superter/internal/history"
	"superter/internal/naming"
	"superter/internal/palette"
	"superter/internal/perm"
	"superter/internal/pty"
	"superter/internal/shim"
	"superter/internal/state"
	"superter/internal/terminal"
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
	Terminal       string
	AutoTitleCount int
	NameSource     NameSource
}

// TrackedPane describes a running pane's PID and terminal-mode guard/liveness configuration.
type TrackedPane struct {
	PaneID          string
	PID             uint32
	Terminal        terminal.Kind
	Mode            string
	GuardPowerShell bool
	AgyProcessNames []string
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
	Terminal         string `json:"terminal"`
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
	Backends     *terminal.Registry
	HasProcess   func(pid uint32, exeNames []string) (alive bool, ok bool)
	KillInWSL    func(logPathWSL string) error
	HasWSL       func(pid uint32) (alive bool, ok bool)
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
	info           Info
	backend        terminal.Backend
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
	if d.Backends == nil {
		d.Backends = terminal.NewRegistry(
			terminal.KindWSL,
			terminal.NewWSL(terminal.WSLConfig{
				CmdExe:       d.CmdExe,
				ShimDir:      d.ShimDir,
				LogDirWSL:    d.LogDirWSL,
				HistoryJSONL: d.HistoryJSONL,
				KillInWSL:    d.KillInWSL,
			}),
		)
	}
	return &Manager{d: d, panes: map[string]*pane{}, conv: map[string]string{}}
}

func toLaunchMode(m Mode) terminal.LaunchMode {
	switch m {
	case ModeAgy:
		return terminal.LaunchAgy
	case ModeResume:
		return terminal.LaunchResume
	default:
		return terminal.LaunchPlain
	}
}

func newID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return "p" + hex.EncodeToString(b)
}

func (m *Manager) Create(dir string, mode Mode, cols, rows int) (Info, error) {
	return m.CreateWithTerminal(dir, mode, "", cols, rows)
}

func (m *Manager) CreateWithTerminal(dir string, mode Mode, termKind terminal.Kind, cols, rows int) (Info, error) {
	if mode != ModePlain {
		mode = ModeAgy
	}
	backend, err := m.d.Backends.Resolve(termKind)
	if err != nil {
		return Info{}, err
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
	info := Info{
		Name:     naming.DefaultName(dir, names),
		Color:    palette.NextColor(colors),
		Dir:      dir,
		Terminal: string(backend.Kind()),
	}
	return m.start(backend, info, mode, "", NameSourceDefault, 0, cols, rows)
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
	var openBackend terminal.Backend
	var openInfo Info
	if rec.ConvID != "" {
		if id, open := m.conv[rec.ConvID]; open {
			openPane = m.panes[id]
			openID = id
			openInfo = openPane.info
			openState = openPane.agyState
			openMode = openPane.info.Mode
			openBackend = openPane.backend
			if openPane.sess != nil {
				openPID = uint32(openPane.sess.PID())
			}
		}
	}
	_, paneAlive := m.panes[rec.PaneID]
	m.mu.Unlock()
	if openPane != nil {
		if openMode == string(ModeAgy) && !m.isAgyAliveNow(openBackend, openID, openPID, openState) {
			resumed, err := m.restartLocked(openID, "", true, cols, rows, "resume")
			if err != nil {
				return Info{}, true, err
			}
			return resumed, true, nil
		}
		return openInfo, true, nil
	}

	// Legacy records without a Terminal field belong to the original WSL mode.
	termKind := terminal.NormalizeKind(rec.Terminal)
	if termKind == "" {
		termKind = terminal.KindWSL
	}
	backend, err := m.d.Backends.Resolve(termKind)
	if err != nil {
		return Info{}, false, err
	}

	// The pane that last ran this conversation may have left an agy behind; never touch a live pane.
	if rec.PaneID != "" && !paneAlive {
		_ = backend.CleanupPane(m.d.DataDir, rec.PaneID, 0)
	}
	info := Info{
		Name:     rec.Name,
		Color:    rec.Color,
		Dir:      rec.Dir,
		ConvID:   rec.ConvID,
		Terminal: string(backend.Kind()),
	}
	if info.Color == "" {
		info.Color = palette.Colors[0]
	}
	mode, carry := ModeResume, ""
	if rec.ConvID == "" {
		mode, carry = ModePlain, rec.Key
	}
	nameSource, autoTitleCount := resolveHistoryNaming(rec)
	got, err := m.start(backend, info, mode, carry, nameSource, autoTitleCount, cols, rows)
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

func (m *Manager) start(backend terminal.Backend, info Info, mode Mode, carryKey string, nameSource NameSource, autoTitleCount int, cols, rows int) (Info, error) {
	info.ID = newID()
	info.Terminal = string(backend.Kind())
	agyState := AgyStateNone
	if mode == ModeAgy || mode == ModeResume {
		info.Mode = string(ModeAgy)
		agyState = AgyStateStarting
	} else {
		info.Mode = string(ModePlain)
	}
	if nameSource == "" {
		nameSource = NameSourceDefault
	}
	statePath := backend.StatePathLocal(m.d.DataDir, info.ID)
	logPath := backend.LogPathLocal(m.d.DataDir, info.ID)
	if dir := filepath.Dir(statePath); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	os.Remove(statePath)
	spec, err := backend.BuildLaunch(terminal.LaunchRequest{
		PaneID:  info.ID,
		Mode:    toLaunchMode(mode),
		Dir:     info.Dir,
		ConvID:  info.ConvID,
		DataDir: m.d.DataDir,
		BaseEnv: m.launchEnv(backend),
	})
	if err != nil {
		return Info{}, err
	}
	// Only the WSL backend runs the PreToolUse permission hook.
	if info.Mode == string(ModeAgy) && backend.Kind() == terminal.KindWSL {
		info.PermissionPolicy = string(perm.PolicyAuto)
		_ = perm.WritePanePolicy(m.d.DataDir, info.ID, perm.PolicyAuto)
	}
	sess, err := m.d.Start(pty.Options{CmdLine: spec.CmdLine, Dir: spec.Dir, Env: spec.Env, Cols: cols, Rows: rows})
	if err != nil {
		perm.RemovePanePolicy(m.d.DataDir, info.ID)
		return Info{}, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &pane{
		info:           info,
		backend:        backend,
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
		m.d.Follow(ctx, logPath, func(id string) { m.onConv(p, id) })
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

func (m *Manager) launchEnv(backend terminal.Backend) []string {
	if backend.Kind() != terminal.KindWSL {
		return m.d.BaseEnv
	}
	out := make([]string, 0, len(m.d.BaseEnv)+2)
	existingWSLENV := ""
	for _, kv := range m.d.BaseEnv {
		key, value, _ := strings.Cut(kv, "=")
		if strings.EqualFold(key, "WSLENV") {
			existingWSLENV = value
			continue
		}
		if !strings.EqualFold(key, "SUPERTER_PERM_DIR") {
			out = append(out, kv)
		}
	}
	wslEnv := perm.MergeWSLENV(existingWSLENV, "SUPERTER_PANE_ID", "SUPERTER_PERM_DIR")
	return append(out,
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
		Color: p.info.Color, Dir: p.info.Dir, Terminal: p.info.Terminal,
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
			Terminal:       p.info.Terminal,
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
	if p.info.PermissionPolicy == "" {
		m.mu.Unlock()
		return PermissionPolicyResult{}, errors.New("权限标准仅适用于 WSL 的 agy 窗格")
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
	pBackend := p.backend
	m.mu.Unlock()

	if !force && m.isAgyAliveNow(pBackend, id, pid, cachedState) {
		return Info{}, ErrAgyRunning
	}
	return m.restartLocked(id, "", true, cols, rows, "resume")
}

// UpdateAgyLiveness reconciles per-pane state files and process presence for all open agy panes.
func (m *Manager) UpdateAgyLiveness(hasAgyByPID map[uint32]bool, snapshotOK bool) {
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
		statePath := shim.StatePathWin(m.d.DataDir, id)
		if p.backend != nil {
			statePath = p.backend.StatePathLocal(m.d.DataDir, id)
		}
		marker := shim.ReadState(statePath)
		hasAgy := snapshotOK && hasAgyByPID[uint32(p.sess.PID())]

		next := p.agyState
		switch {
		case hasAgy:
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

func (m *Manager) isAgyAliveNow(backend terminal.Backend, id string, pid uint32, cachedState AgyState) bool {
	if pid > 0 {
		if m.d.HasProcess != nil && backend != nil {
			if alive, ok := m.d.HasProcess(pid, backend.AgyProcessNames()); ok {
				return alive
			}
		} else if m.d.HasWSL != nil && (backend == nil || backend.Kind() == terminal.KindWSL) {
			if alive, ok := m.d.HasWSL(pid); ok {
				return alive
			}
		}
	}
	statePath := shim.StatePathWin(m.d.DataDir, id)
	if backend != nil {
		statePath = backend.StatePathLocal(m.d.DataDir, id)
	}
	if shim.ReadState(statePath) == "exited" {
		return false
	}
	return cachedState != AgyStateExited
}

// restartLocked replaces a pane's PTY in-place while preserving its terminal backend. Caller must hold m.startMu.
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
	pBackend := p.backend
	nameSource := p.nameSource
	curName := p.info.Name
	createdAt := p.createdAt
	var oldPID uint32
	if oldSess != nil {
		oldPID = uint32(oldSess.PID())
	}
	m.mu.Unlock()

	wasAlive := paneMode == string(ModeAgy) && m.isAgyAliveNow(pBackend, id, oldPID, oldState)

	// Capture any conversation ID written right before restart.
	convID := oldConvID
	if convID == "" && carryConv && paneMode == string(ModeAgy) {
		logPath := pBackend.LogPathLocal(m.d.DataDir, id)
		if data, err := os.ReadFile(logPath); err == nil && len(data) > 0 {
			var tr convlog.Tracker
			if found, _ := tr.Feed(data); strings.TrimSpace(found) != "" {
				convID = strings.TrimSpace(found)
			}
		}
		if convID == "" {
			if histPath := pBackend.HistoryJSONL(); histPath != "" {
				if wsKey, caseInsensitive, ok := pBackend.WorkspaceKey(oldDir); ok {
					if found, ok := convlog.FromHistoryJSONLMatch(histPath, wsKey, caseInsensitive, createdAt, m.d.Now()); ok {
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
	}

	// Stop old PTY and run mode-specific process cleanup.
	if oldSess != nil {
		if wasAlive {
			oldSess.Write([]byte{3})
			oldSess.Write([]byte{3})
			time.Sleep(m.d.CtrlCWait)
		}
		oldSess.Close()
	}
	if paneMode == string(ModeAgy) {
		_ = pBackend.CleanupPane(m.d.DataDir, id, oldPID)
	}
	statePath := pBackend.StatePathLocal(m.d.DataDir, id)
	os.Remove(statePath)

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
	if curPolicy != "" {
		if pol, err := perm.Normalize(curPolicy); err == nil {
			restartPolicy = pol
		}
		_ = perm.WritePanePolicy(m.d.DataDir, id, restartPolicy)
	}

	if dir := filepath.Dir(statePath); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	spec, err := pBackend.BuildLaunch(terminal.LaunchRequest{
		PaneID:  id,
		Mode:    toLaunchMode(launchMode),
		Dir:     targetDir,
		ConvID:  convID,
		DataDir: m.d.DataDir,
		BaseEnv: m.launchEnv(pBackend),
	})
	if err != nil {
		m.mu.Lock()
		p.restarting = false
		m.mu.Unlock()
		p.closeOnce.Do(func() { m.finish(p) })
		return Info{}, err
	}
	if restartPolicy == perm.PolicyAllowAll {
		spec.CmdLine += " --dangerously-skip-permissions"
	}
	newSess, err := m.d.Start(pty.Options{CmdLine: spec.CmdLine, Dir: spec.Dir, Env: spec.Env, Cols: cols, Rows: rows})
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

// TrackedPanes returns per-pane PID and terminal-mode patrol/liveness metadata for open panes.
func (m *Manager) TrackedPanes() []TrackedPane {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]TrackedPane, 0, len(m.order))
	for _, id := range m.order {
		p := m.panes[id]
		if p == nil || p.closing || p.restarting || p.sess == nil {
			continue
		}
		tp := TrackedPane{
			PaneID:          id,
			PID:             uint32(p.sess.PID()),
			Mode:            p.info.Mode,
			GuardPowerShell: true,
			AgyProcessNames: []string{"wsl.exe"},
		}
		if p.backend != nil {
			tp.Terminal = p.backend.Kind()
			tp.GuardPowerShell = p.backend.GuardPowerShell()
			tp.AgyProcessNames = append([]string(nil), p.backend.AgyProcessNames()...)
		}
		out = append(out, tp)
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
	pBackend := p.backend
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

	var rootPID uint32
	if sess != nil {
		rootPID = uint32(sess.PID())
		sess.Close()
	}
	p.cancel()
	<-p.followDone // final log read may still report a conversation ID
	if pBackend != nil {
		_ = pBackend.CleanupPane(m.d.DataDir, p.info.ID, rootPID)
	}

	m.mu.Lock()
	convID, key := p.info.ConvID, p.key
	m.mu.Unlock()
	if convID == "" && key == "" && pBackend != nil && m.mayHaveRunAgy(p) {
		if histPath := pBackend.HistoryJSONL(); histPath != "" {
			if wsKey, caseInsensitive, ok := pBackend.WorkspaceKey(p.info.Dir); ok {
				if id, ok := convlog.FromHistoryJSONLMatch(histPath, wsKey, caseInsensitive, p.createdAt, m.d.Now()); ok {
					m.mu.Lock()
					_, openElsewhere := m.conv[id]
					m.mu.Unlock()
					if !openElsewhere {
						convID = id
					}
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
	logPath := shim.LogPathWin(m.d.DataDir, p.info.ID)
	statePath := shim.StatePathWin(m.d.DataDir, p.info.ID)
	if pBackend != nil {
		logPath = pBackend.LogPathLocal(m.d.DataDir, p.info.ID)
		statePath = pBackend.StatePathLocal(m.d.DataDir, p.info.ID)
	}
	os.Remove(logPath)
	os.Remove(statePath)
	perm.RemovePanePolicy(m.d.DataDir, p.info.ID)
	if m.d.Events != nil {
		m.d.Events.Exit(p.info.ID)
	}
}

// mayHaveRunAgy reports whether the pane could have run agy: agy panes always, plain panes only if a log was written.
func (m *Manager) mayHaveRunAgy(p *pane) bool {
	if p.mode != ModePlain {
		return true
	}
	logPath := shim.LogPathWin(m.d.DataDir, p.info.ID)
	if p.backend != nil {
		logPath = p.backend.LogPathLocal(m.d.DataDir, p.info.ID)
	}
	_, err := os.Stat(logPath)
	return err == nil
}
