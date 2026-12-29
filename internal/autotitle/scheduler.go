package autotitle

import (
	"context"
	"strings"
	"sync"
	"time"
)

const (
	DefaultReadTimeout      = 500 * time.Millisecond
	DefaultSummarizeTimeout = 50 * time.Second
	DefaultRetryBackoff     = 15 * time.Second
	DefaultMaxConcurrent    = 2
)

// Candidate describes one open agy pane eligible for automatic titling.
type Candidate struct {
	PaneID         string
	ConvID         string
	Terminal       string
	AutoTitleCount int
}

// Summarizer runs the background summarization model and returns raw stdout bytes.
type Summarizer func(ctx context.Context, prompt string) ([]byte, error)

// SchedulerConfig injects pane discovery, transcript resolution, summarization, and title application hooks.
type SchedulerConfig struct {
	Candidates        func() []Candidate
	TranscriptPath    func(convID string) string
	TranscriptPathFor func(cand Candidate) string
	Summarize         Summarizer
	SummarizeFor      func(ctx context.Context, cand Candidate, prompt string) ([]byte, error)
	Apply             func(paneID, convID, title string, turnCount int) bool
	Now               func() time.Time
	ReadTimeout       time.Duration
	SummarizeTimeout  time.Duration
	RetryBackoff      time.Duration
	MaxConcurrent     int
}

type paneState struct {
	convID      string
	scan        ScanState
	gen         uint64
	inFlight    bool
	cancel      context.CancelFunc
	lastApplied int
	failTurn    int
	failCount   int
	nextRetry   time.Time
	givenUpTurn int
}

// Scheduler coordinates incremental transcript scanning and bounded background title summarization.
type Scheduler struct {
	cfg      SchedulerConfig
	mu       sync.Mutex
	panes    map[string]*paneState
	sem      chan struct{}
	notifyCh chan struct{}
}

func NewScheduler(cfg SchedulerConfig) *Scheduler {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.ReadTimeout <= 0 {
		cfg.ReadTimeout = DefaultReadTimeout
	}
	if cfg.SummarizeTimeout <= 0 {
		cfg.SummarizeTimeout = DefaultSummarizeTimeout
	}
	if cfg.RetryBackoff <= 0 {
		cfg.RetryBackoff = DefaultRetryBackoff
	}
	if cfg.MaxConcurrent <= 0 {
		cfg.MaxConcurrent = DefaultMaxConcurrent
	}
	return &Scheduler{
		cfg:      cfg,
		panes:    make(map[string]*paneState),
		sem:      make(chan struct{}, cfg.MaxConcurrent),
		notifyCh: make(chan struct{}, 1),
	}
}

// Notify triggers an asynchronous scheduling pass when Run is active.
func (s *Scheduler) Notify() {
	if s == nil {
		return
	}
	select {
	case s.notifyCh <- struct{}{}:
	default:
	}
}

// OnConv cancels any in-flight job for paneID if it switched to a different convID, then wakes the scheduler.
func (s *Scheduler) OnConv(paneID, convID string) {
	if s == nil || paneID == "" {
		return
	}
	convID = strings.TrimSpace(convID)
	s.mu.Lock()
	if ps, ok := s.panes[paneID]; ok && ps.convID != convID {
		if ps.cancel != nil {
			ps.cancel()
		}
		delete(s.panes, paneID)
	}
	s.mu.Unlock()
	s.Notify()
}

// ForgetPane cancels any in-flight summarization for paneID and removes its cached state.
func (s *Scheduler) ForgetPane(paneID string) {
	if s == nil || paneID == "" {
		return
	}
	s.mu.Lock()
	if ps, ok := s.panes[paneID]; ok {
		if ps.cancel != nil {
			ps.cancel()
		}
		delete(s.panes, paneID)
	}
	s.mu.Unlock()
}

// Run loops on interval and Notify wakeups until ctx is canceled.
func (s *Scheduler) Run(ctx context.Context, interval time.Duration) {
	if s == nil {
		return
	}
	if interval <= 0 {
		interval = 2 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	defer s.cancelAll()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Step(ctx)
		case <-s.notifyCh:
			s.Step(ctx)
		}
	}
}

func (s *Scheduler) cancelAll() {
	s.mu.Lock()
	for id, ps := range s.panes {
		if ps.cancel != nil {
			ps.cancel()
		}
		delete(s.panes, id)
	}
	s.mu.Unlock()
}

// Step performs one pass over all current candidates, scanning transcripts and dispatching bounded summary workers.
func (s *Scheduler) Step(ctx context.Context) {
	if s == nil || s.cfg.Candidates == nil || (s.cfg.TranscriptPath == nil && s.cfg.TranscriptPathFor == nil) || (s.cfg.Summarize == nil && s.cfg.SummarizeFor == nil) || s.cfg.Apply == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return
	}

	cands := s.cfg.Candidates()
	live := make(map[string]struct{}, len(cands))
	for _, c := range cands {
		live[c.PaneID] = struct{}{}
	}

	// Prune panes no longer eligible (closed, manually renamed, or already at 3 turns).
	s.mu.Lock()
	for id, ps := range s.panes {
		if _, ok := live[id]; !ok {
			if ps.cancel != nil {
				ps.cancel()
			}
			delete(s.panes, id)
		}
	}
	s.mu.Unlock()

	for _, cand := range cands {
		if ctx.Err() != nil {
			return
		}
		s.stepCandidate(ctx, cand)
	}
}

func (s *Scheduler) stepCandidate(ctx context.Context, cand Candidate) {
	convID := strings.TrimSpace(cand.ConvID)
	if cand.PaneID == "" || convID == "" || cand.AutoTitleCount >= MaxTurns {
		return
	}

	s.mu.Lock()
	ps, ok := s.panes[cand.PaneID]
	if !ok || ps.convID != convID {
		if ok && ps.cancel != nil {
			ps.cancel()
		}
		ps = &paneState{
			convID:      convID,
			lastApplied: cand.AutoTitleCount,
		}
		s.panes[cand.PaneID] = ps
	}
	if cand.AutoTitleCount > ps.lastApplied {
		ps.lastApplied = cand.AutoTitleCount
	}
	if ps.inFlight {
		s.mu.Unlock()
		return
	}
	scanCopy := cloneScanState(ps.scan)
	s.mu.Unlock()

	var transcriptPath string
	if s.cfg.TranscriptPathFor != nil {
		transcriptPath = s.cfg.TranscriptPathFor(cand)
	} else {
		transcriptPath = s.cfg.TranscriptPath(convID)
	}
	turns, okScan := s.scanWithTimeout(&scanCopy, convID, transcriptPath)
	if !okScan {
		return
	}

	now := s.cfg.Now()
	s.mu.Lock()
	cur, exists := s.panes[cand.PaneID]
	if !exists || cur != ps || cur.convID != convID || cur.inFlight {
		s.mu.Unlock()
		return
	}
	cur.scan = scanCopy
	turnCount := len(turns)
	if turnCount > MaxTurns {
		turnCount = MaxTurns
		turns = turns[:MaxTurns]
	}
	if turnCount == 0 || turnCount <= cur.lastApplied || turnCount <= cur.givenUpTurn {
		s.mu.Unlock()
		return
	}
	if cur.failTurn == turnCount && cur.failCount > 0 && now.Before(cur.nextRetry) {
		s.mu.Unlock()
		return
	}

	select {
	case s.sem <- struct{}{}:
	default:
		s.mu.Unlock()
		return
	}

	reqCtx, cancel := context.WithTimeout(ctx, s.cfg.SummarizeTimeout)
	cur.gen++
	gen := cur.gen
	cur.inFlight = true
	cur.cancel = cancel
	s.mu.Unlock()

	prompt := BuildPrompt(turns)
	go s.runWorker(ctx, reqCtx, cancel, cand, convID, cur, gen, turnCount, prompt)
}

func (s *Scheduler) runWorker(
	parentCtx context.Context,
	reqCtx context.Context,
	cancel context.CancelFunc,
	cand Candidate,
	convID string,
	ps *paneState,
	gen uint64,
	turnCount int,
	prompt string,
) {
	paneID := cand.PaneID
	defer func() {
		cancel()
		<-s.sem
		s.Notify()
	}()

	var raw []byte
	var err error
	if s.cfg.SummarizeFor != nil {
		raw, err = s.cfg.SummarizeFor(reqCtx, cand, prompt)
	} else {
		raw, err = s.cfg.Summarize(reqCtx, prompt)
	}
	if err == nil && reqCtx.Err() != nil {
		err = reqCtx.Err()
	}
	var title string
	if err == nil {
		title, err = ParseAndSanitizeOutput(raw)
	}

	s.mu.Lock()
	cur, exists := s.panes[paneID]
	stillValid := exists && cur == ps && cur.gen == gen && cur.convID == convID && parentCtx.Err() == nil
	if !stillValid {
		if exists && cur == ps && cur.gen == gen {
			cur.inFlight = false
			cur.cancel = nil
		}
		s.mu.Unlock()
		return
	}
	if err != nil {
		cur.inFlight = false
		cur.cancel = nil
		if cur.failTurn != turnCount {
			cur.failTurn = turnCount
			cur.failCount = 1
			cur.nextRetry = s.cfg.Now().Add(s.cfg.RetryBackoff)
		} else {
			cur.failCount++
			cur.givenUpTurn = turnCount
		}
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	applied := s.cfg.Apply(paneID, convID, title, turnCount)

	s.mu.Lock()
	if cur2, ok2 := s.panes[paneID]; ok2 && cur2 == ps && cur2.gen == gen {
		cur2.inFlight = false
		cur2.cancel = nil
		if cur2.convID == convID && applied && turnCount > cur2.lastApplied {
			cur2.lastApplied = turnCount
			cur2.failTurn = 0
			cur2.failCount = 0
		}
	}
	s.mu.Unlock()
}

func (s *Scheduler) scanWithTimeout(st *ScanState, convID, transcriptPath string) ([]Turn, bool) {
	type res struct {
		turns []Turn
		err   error
	}
	ch := make(chan res, 1)
	go func() {
		turns, err := UpdateScan(st, convID, transcriptPath)
		ch <- res{turns: turns, err: err}
	}()
	timer := time.NewTimer(s.cfg.ReadTimeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.turns, r.err == nil
	case <-timer.C:
		return nil, false
	}
}

func cloneScanState(st ScanState) ScanState {
	out := st
	if len(st.Head) > 0 {
		out.Head = append([]byte(nil), st.Head...)
	}
	if len(st.Partial) > 0 {
		out.Partial = append([]byte(nil), st.Partial...)
	}
	if len(st.Turns) > 0 {
		out.Turns = cloneTurns(st.Turns)
	}
	return out
}
