package autotitle

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", msg)
}

func TestScheduler_ProgressiveOneToThreeTurns(t *testing.T) {
	dir := t.TempDir()
	tp := filepath.Join(dir, "c1.jsonl")

	var mu sync.Mutex
	autoCount := 0
	var applied []struct {
		title string
		count int
	}
	var sumCalls atomic.Int32

	sched := NewScheduler(SchedulerConfig{
		Candidates: func() []Candidate {
			mu.Lock()
			defer mu.Unlock()
			if autoCount >= MaxTurns {
				return nil
			}
			return []Candidate{{PaneID: "p1", ConvID: "c1", AutoTitleCount: autoCount}}
		},
		TranscriptPath: func(convID string) string { return tp },
		Summarize: func(ctx context.Context, prompt string) ([]byte, error) {
			n := sumCalls.Add(1)
			return []byte(fmt.Sprintf(`{"status":"SUCCESS","response":"第%d版标题"}`, n)), nil
		},
		Apply: func(paneID, convID, title string, turnCount int) bool {
			mu.Lock()
			defer mu.Unlock()
			if turnCount <= autoCount {
				return false
			}
			autoCount = turnCount
			applied = append(applied, struct {
				title string
				count int
			}{title: title, count: turnCount})
			return true
		},
	})

	ctx := context.Background()

	// Turn 1
	writeJSONL(t, tp, []string{
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>第一条需求</USER_REQUEST>"}),
	})
	sched.Step(ctx)
	waitUntil(t, time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(applied) == 1
	}, "turn 1 apply")
	if applied[0].count != 1 || applied[0].title != "第1版标题" {
		t.Fatalf("turn 1 applied = %+v", applied[0])
	}

	// Repeated Step with no new turn must not summarize again.
	sched.Step(ctx)
	time.Sleep(25 * time.Millisecond)
	if sumCalls.Load() != 1 {
		t.Fatalf("unexpected duplicate summarize call: %d", sumCalls.Load())
	}

	// Turn 2
	appendJSONL(t, tp, []string{
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>第二条补充</USER_REQUEST>"}),
	})
	sched.Step(ctx)
	waitUntil(t, time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(applied) == 2
	}, "turn 2 apply")
	if applied[1].count != 2 {
		t.Fatalf("turn 2 applied = %+v", applied[1])
	}

	// Turn 3
	appendJSONL(t, tp, []string{
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>第三条定案</USER_REQUEST>"}),
	})
	sched.Step(ctx)
	waitUntil(t, time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(applied) == 3
	}, "turn 3 apply")
	if applied[2].count != 3 {
		t.Fatalf("turn 3 applied = %+v", applied[2])
	}

	// Turn 4 must not trigger any further summary.
	appendJSONL(t, tp, []string{
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>第四条</USER_REQUEST>"}),
	})
	sched.Step(ctx)
	time.Sleep(25 * time.Millisecond)
	if sumCalls.Load() != 3 {
		t.Fatalf("turn 4 should not trigger summarize, calls=%d", sumCalls.Load())
	}
}

func TestScheduler_CoalescesAndRespectsManualOverride(t *testing.T) {
	dir := t.TempDir()
	tp := filepath.Join(dir, "c1.jsonl")
	writeJSONL(t, tp, []string{
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>首条提问</USER_REQUEST>"}),
	})

	gate := make(chan struct{})
	started1 := make(chan struct{})
	var mu sync.Mutex
	autoCount := 0
	var appliedCounts []int
	var calls atomic.Int32

	sched := NewScheduler(SchedulerConfig{
		Candidates: func() []Candidate {
			mu.Lock()
			defer mu.Unlock()
			if autoCount >= MaxTurns {
				return nil
			}
			return []Candidate{{PaneID: "p1", ConvID: "c1", AutoTitleCount: autoCount}}
		},
		TranscriptPath: func(string) string { return tp },
		Summarize: func(ctx context.Context, prompt string) ([]byte, error) {
			c := calls.Add(1)
			if c == 1 {
				close(started1)
				<-gate
				return []byte(`{"response":"首版标题"}`), nil
			}
			return []byte(`{"response":"收敛三轮标题"}`), nil
		},
		Apply: func(paneID, convID, title string, turnCount int) bool {
			mu.Lock()
			defer mu.Unlock()
			autoCount = turnCount
			appliedCounts = append(appliedCounts, turnCount)
			return true
		},
	})

	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()
	go sched.Run(runCtx, time.Hour)
	sched.Notify()
	<-started1

	// While turn 1 is in-flight, user sends turns 2 and 3.
	appendJSONL(t, tp, []string{
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>第二条</USER_REQUEST>"}),
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>第三条</USER_REQUEST>"}),
	})
	sched.Step(runCtx)
	time.Sleep(25 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("pane must remain single-flight while turn 1 runs, calls=%d", calls.Load())
	}

	// Release turn 1 -> applies 1, then Run picks up Notify and coalesces straight to 3!
	close(gate)
	waitUntil(t, time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(appliedCounts) == 2 && appliedCounts[1] == 3
	}, "coalesced turn 3 apply")
	if calls.Load() != 2 {
		t.Fatalf("expected exactly 2 calls (turn 1 then coalesced turn 3), got %d", calls.Load())
	}

	// Manual override path: Apply returns false and pane is removed from Candidates -> no further calls.
	tp2 := filepath.Join(dir, "c2.jsonl")
	writeJSONL(t, tp2, []string{
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>手动测试</USER_REQUEST>"}),
	})
	var manCalls atomic.Int32
	manualLocked := false
	sched2 := NewScheduler(SchedulerConfig{
		Candidates: func() []Candidate {
			mu.Lock()
			defer mu.Unlock()
			if manualLocked {
				return nil
			}
			return []Candidate{{PaneID: "p2", ConvID: "c2", AutoTitleCount: 0}}
		},
		TranscriptPath: func(string) string { return tp2 },
		Summarize: func(ctx context.Context, prompt string) ([]byte, error) {
			manCalls.Add(1)
			return []byte(`{"response":"被拒标题"}`), nil
		},
		Apply: func(paneID, convID, title string, turnCount int) bool {
			mu.Lock()
			manualLocked = true
			mu.Unlock()
			return false
		},
	})
	sched2.Step(context.Background())
	waitUntil(t, time.Second, func() bool { return manCalls.Load() == 1 }, "first manual test call")
	time.Sleep(25 * time.Millisecond)
	sched2.Step(context.Background())
	time.Sleep(25 * time.Millisecond)
	if manCalls.Load() != 1 {
		t.Fatalf("should stop calling after manual override, calls=%d", manCalls.Load())
	}
}

func TestScheduler_GlobalConcurrencyCapAndCancelOnForgetOrConvSwitch(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{}
	for _, cid := range []string{"c1", "c2", "c3", "c4"} {
		p := filepath.Join(dir, cid+".jsonl")
		writeJSONL(t, p, []string{
			mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>任务" + cid + "</USER_REQUEST>"}),
		})
		files[cid] = p
	}

	var active, maxSeen atomic.Int32
	var doneCount atomic.Int32
	block := make(chan struct{})
	var mu sync.Mutex
	doneMap := map[string]bool{}

	sched := NewScheduler(SchedulerConfig{
		MaxConcurrent: 2,
		Candidates: func() []Candidate {
			mu.Lock()
			defer mu.Unlock()
			var out []Candidate
			for i, cid := range []string{"c1", "c2", "c3", "c4"} {
				pid := fmt.Sprintf("p%d", i+1)
				if !doneMap[pid] {
					out = append(out, Candidate{PaneID: pid, ConvID: cid, AutoTitleCount: 0})
				}
			}
			return out
		},
		TranscriptPath: func(cid string) string { return files[cid] },
		Summarize: func(ctx context.Context, prompt string) ([]byte, error) {
			cur := active.Add(1)
			for {
				prev := maxSeen.Load()
				if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer active.Add(-1)
			select {
			case <-block:
				return []byte(`{"response":"并发标题"}`), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		Apply: func(paneID, convID, title string, turnCount int) bool {
			mu.Lock()
			doneMap[paneID] = true
			mu.Unlock()
			doneCount.Add(1)
			return true
		},
	})

	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()
	go sched.Run(runCtx, time.Hour)
	sched.Notify()

	waitUntil(t, time.Second, func() bool { return active.Load() == 2 }, "2 active concurrent workers")
	time.Sleep(30 * time.Millisecond)
	if maxSeen.Load() > 2 {
		t.Fatalf("exceeded MaxConcurrent=2: maxSeen=%d", maxSeen.Load())
	}
	close(block)
	waitUntil(t, time.Second, func() bool { return doneCount.Load() == 4 }, "all 4 panes completed")

	// Verify ForgetPane and OnConv cancel in-flight contexts immediately.
	pForget := filepath.Join(dir, "cf.jsonl")
	writeJSONL(t, pForget, []string{
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>取消测试</USER_REQUEST>"}),
	})
	canceled := make(chan struct{}, 2)
	started := make(chan struct{}, 2)
	var appliedAfterCancel atomic.Int32
	curConv := "cf"
	var convMu sync.Mutex

	schedCancel := NewScheduler(SchedulerConfig{
		Candidates: func() []Candidate {
			convMu.Lock()
			defer convMu.Unlock()
			return []Candidate{{PaneID: "pf", ConvID: curConv, AutoTitleCount: 0}}
		},
		TranscriptPath: func(cid string) string { return pForget },
		Summarize: func(ctx context.Context, prompt string) ([]byte, error) {
			started <- struct{}{}
			<-ctx.Done()
			canceled <- struct{}{}
			return nil, ctx.Err()
		},
		Apply: func(string, string, string, int) bool {
			appliedAfterCancel.Add(1)
			return true
		},
	})
	schedCancel.Step(context.Background())
	<-started
	schedCancel.ForgetPane("pf")
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("ForgetPane did not cancel in-flight context")
	}

	// Re-trigger and test OnConv switching convID cancels in-flight context.
	schedCancel.Step(context.Background())
	<-started
	convMu.Lock()
	curConv = "cf-new"
	convMu.Unlock()
	schedCancel.OnConv("pf", "cf-new")
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("OnConv did not cancel in-flight context on convID change")
	}
	if appliedAfterCancel.Load() != 0 {
		t.Fatalf("Apply must not be called after cancel, got %d", appliedAfterCancel.Load())
	}
}

func TestScheduler_RetryOnceAfterBackoffThenGiveUpUntilNextTurn(t *testing.T) {
	dir := t.TempDir()
	tp := filepath.Join(dir, "c1.jsonl")
	writeJSONL(t, tp, []string{
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>失败重试测试</USER_REQUEST>"}),
	})

	var mu sync.Mutex
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	autoCount := 0
	var calls atomic.Int32
	shouldFail := true

	sched := NewScheduler(SchedulerConfig{
		RetryBackoff: 15 * time.Second,
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
		Candidates: func() []Candidate {
			mu.Lock()
			defer mu.Unlock()
			return []Candidate{{PaneID: "p1", ConvID: "c1", AutoTitleCount: autoCount}}
		},
		TranscriptPath: func(string) string { return tp },
		Summarize: func(ctx context.Context, prompt string) ([]byte, error) {
			calls.Add(1)
			mu.Lock()
			fail := shouldFail
			mu.Unlock()
			if fail {
				return nil, errors.New("agy timeout")
			}
			return []byte(`{"response":"恢复后成功标题"}`), nil
		},
		Apply: func(paneID, convID, title string, turnCount int) bool {
			mu.Lock()
			autoCount = turnCount
			mu.Unlock()
			return true
		},
	})

	ctx := context.Background()
	// Attempt 1 fails.
	sched.Step(ctx)
	waitUntil(t, time.Second, func() bool { return calls.Load() == 1 }, "attempt 1")
	time.Sleep(20 * time.Millisecond)

	// Immediate Step within backoff must NOT retry.
	sched.Step(ctx)
	time.Sleep(20 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("retried too early inside backoff: calls=%d", calls.Load())
	}

	// Advance clock by 15s -> retry #1 (total call 2), also fails -> gives up for turn 1.
	mu.Lock()
	now = now.Add(15 * time.Second)
	mu.Unlock()
	sched.Step(ctx)
	waitUntil(t, time.Second, func() bool { return calls.Load() == 2 }, "retry attempt 2")
	time.Sleep(20 * time.Millisecond)

	// Advance clock further -> must NOT retry turn 1 again!
	mu.Lock()
	now = now.Add(time.Minute)
	mu.Unlock()
	sched.Step(ctx)
	time.Sleep(20 * time.Millisecond)
	if calls.Load() != 2 {
		t.Fatalf("must give up after 1 retry on turn 1, calls=%d", calls.Load())
	}

	// Turn 2 arrives -> immediately triggers again and succeeds!
	mu.Lock()
	shouldFail = false
	mu.Unlock()
	appendJSONL(t, tp, []string{
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>第二条恢复</USER_REQUEST>"}),
	})
	sched.Step(ctx)
	waitUntil(t, time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return autoCount == 2
	}, "turn 2 recovery apply")
	if calls.Load() != 3 {
		t.Fatalf("expected 3 total calls, got %d", calls.Load())
	}
}

func TestScheduler_SummarizeTimeoutTriggersBackoffAndGiveUp(t *testing.T) {
	dir := t.TempDir()
	tp := filepath.Join(dir, "c-timeout.jsonl")
	writeJSONL(t, tp, []string{
		mustMarshalLine(t, map[string]any{"source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "<USER_REQUEST>超时退避测试</USER_REQUEST>"}),
	})

	var mu sync.Mutex
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	var calls atomic.Int32

	sched := NewScheduler(SchedulerConfig{
		SummarizeTimeout: 30 * time.Millisecond,
		RetryBackoff:     15 * time.Second,
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
		Candidates: func() []Candidate {
			return []Candidate{{PaneID: "pt", ConvID: "c-timeout", AutoTitleCount: 0}}
		},
		TranscriptPath: func(string) string { return tp },
		Summarize: func(ctx context.Context, prompt string) ([]byte, error) {
			calls.Add(1)
			<-ctx.Done()
			return nil, ctx.Err()
		},
		Apply: func(string, string, string, int) bool { return true },
	})

	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()
	go sched.Run(runCtx, time.Hour)
	sched.Notify()

	// Attempt 1 hits SummarizeTimeout; must enter backoff rather than looping infinitely!
	waitUntil(t, time.Second, func() bool { return calls.Load() == 1 }, "timeout attempt 1")
	time.Sleep(120 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("SummarizeTimeout looped instead of entering backoff: calls=%d", calls.Load())
	}

	// Advance clock by 15s -> retry #1 (total calls == 2), also times out -> gives up on turn 1.
	mu.Lock()
	now = now.Add(15 * time.Second)
	mu.Unlock()
	sched.Notify()
	waitUntil(t, time.Second, func() bool { return calls.Load() == 2 }, "timeout retry attempt 2")
	time.Sleep(120 * time.Millisecond)

	mu.Lock()
	now = now.Add(time.Minute)
	mu.Unlock()
	sched.Notify()
	time.Sleep(80 * time.Millisecond)
	if calls.Load() != 2 {
		t.Fatalf("must give up after 1 retry on timeout, calls=%d", calls.Load())
	}
}
