package worker

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"testing"
	"time"
)

const wait = 5 * time.Second // generous: tests wait on events, not on the clock

// syncBuffer is a log destination that is safe to read while the worker writes.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// fakeCounter answers from a script and reports every call on `called`.
type fakeCounter struct {
	mu      sync.Mutex
	results []result
	calls   int
	called  chan struct{}
	block   bool // when set, Count waits for its context to end
}

type result struct {
	n   int64
	err error
}

func (f *fakeCounter) Count(ctx context.Context) (int64, error) {
	f.mu.Lock()
	i := f.calls
	f.calls++
	var r result
	if len(f.results) > 0 {
		r = f.results[min(i, len(f.results)-1)]
	}
	f.mu.Unlock()

	select {
	case f.called <- struct{}{}:
	default:
	}
	if f.block {
		<-ctx.Done()
		return 0, ctx.Err()
	}
	return r.n, r.err
}

func (f *fakeCounter) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// start runs the worker and returns a stop function that cancels and waits for it.
func start(t *testing.T, u UserCounter) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		u.Run(ctx)
	}()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(wait):
			t.Fatal("worker did not stop after cancel")
		}
	}
}

func waitForCalls(t *testing.T, c *fakeCounter, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		select {
		case <-c.called:
		case <-time.After(wait):
			t.Fatalf("only %d of %d counts happened", i, n)
		}
	}
}

func TestLogsCountOnEveryTick(t *testing.T) {
	logs := &syncBuffer{}
	c := &fakeCounter{called: make(chan struct{}, 100), results: []result{{n: 3}, {n: 4}, {n: 5}}}
	stop := start(t, UserCounter{Counter: c, Interval: 5 * time.Millisecond, Logger: log.New(logs, "", 0)})

	waitForCalls(t, c, 3)
	stop()

	out := logs.String()
	for _, want := range []string{"total users = 3", "total users = 4", "total users = 5"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
}

func TestStopsOnCancelAndCountsNoMore(t *testing.T) {
	c := &fakeCounter{called: make(chan struct{}, 100), results: []result{{n: 1}}}
	stop := start(t, UserCounter{Counter: c, Interval: 5 * time.Millisecond, Logger: log.New(&syncBuffer{}, "", 0)})
	waitForCalls(t, c, 1)
	stop()

	after := c.callCount()
	time.Sleep(50 * time.Millisecond) // ten intervals: a leaked ticker would count again
	if got := c.callCount(); got != after {
		t.Errorf("worker kept counting after stop: %d -> %d", after, got)
	}
}

func TestDoesNotCountBeforeFirstTick(t *testing.T) {
	c := &fakeCounter{called: make(chan struct{}, 100)}
	stop := start(t, UserCounter{Counter: c, Interval: time.Hour, Logger: log.New(&syncBuffer{}, "", 0)})
	time.Sleep(30 * time.Millisecond)
	stop()
	if c.callCount() != 0 {
		t.Errorf("counted %d times before the first interval", c.callCount())
	}
}

func TestKeepsRunningAfterAnError(t *testing.T) {
	logs := &syncBuffer{}
	c := &fakeCounter{called: make(chan struct{}, 100), results: []result{{err: errors.New("db down")}, {n: 7}}}
	stop := start(t, UserCounter{Counter: c, Interval: 5 * time.Millisecond, Logger: log.New(logs, "", 0)})

	waitForCalls(t, c, 3)
	stop()

	out := logs.String()
	if !strings.Contains(out, "count failed: db down") || !strings.Contains(out, "total users = 7") {
		t.Errorf("log:\n%s", out)
	}
}

func TestSlowCountTimesOutAndLoopContinues(t *testing.T) {
	logs := &syncBuffer{}
	c := &fakeCounter{called: make(chan struct{}, 100), block: true}
	stop := start(t, UserCounter{Counter: c, Interval: 5 * time.Millisecond, Timeout: 10 * time.Millisecond, Logger: log.New(logs, "", 0)})

	waitForCalls(t, c, 2) // a second count starts only if the first one timed out
	stop()

	if !strings.Contains(logs.String(), "context deadline exceeded") {
		t.Errorf("timeout was not reported:\n%s", logs.String())
	}
}

func TestCancelDuringCountIsNotReportedAsFailure(t *testing.T) {
	logs := &syncBuffer{}
	c := &fakeCounter{called: make(chan struct{}, 100), block: true}
	stop := start(t, UserCounter{Counter: c, Interval: 5 * time.Millisecond, Timeout: time.Hour, Logger: log.New(logs, "", 0)})

	waitForCalls(t, c, 1) // now blocked inside Count
	stop()

	if out := logs.String(); out != "" {
		t.Errorf("shutdown produced log output:\n%s", out)
	}
}

func TestDefaults(t *testing.T) {
	if DefaultInterval != 10*time.Second {
		t.Errorf("DefaultInterval = %v, the brief says 10s", DefaultInterval)
	}
	// Zero values must not panic (time.NewTicker panics on a non-positive interval).
	c := &fakeCounter{called: make(chan struct{}, 1)}
	stop := start(t, UserCounter{Counter: c})
	stop()
}
