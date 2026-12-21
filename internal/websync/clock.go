package websync

import (
	"sync"
	"time"
)

// Timer is the minimal timer abstraction used by the sync engine.
type Timer interface {
	Stop() bool
}

// Ticker is the minimal ticker abstraction used by the sync engine.
type Ticker interface {
	Stop()
	C() <-chan time.Time
}

// Clock abstracts time and timers so debounce and polling can be deterministic
// in tests.
type Clock interface {
	Now() time.Time
	AfterFunc(d time.Duration, f func()) Timer
	NewTicker(d time.Duration) Ticker
}

// SystemClock is the real-time Clock implementation.
type SystemClock struct{}

// Now returns time.Now().
func (SystemClock) Now() time.Time { return time.Now() }

type systemTimer struct{ t *time.Timer }

func (t systemTimer) Stop() bool { return t.t.Stop() }

// AfterFunc schedules f after d.
func (SystemClock) AfterFunc(d time.Duration, f func()) Timer {
	return systemTimer{t: time.AfterFunc(d, f)}
}

type systemTicker struct{ t *time.Ticker }

func (t systemTicker) Stop()               { t.t.Stop() }
func (t systemTicker) C() <-chan time.Time { return t.t.C }

// NewTicker creates a real ticker.
func (SystemClock) NewTicker(d time.Duration) Ticker {
	return systemTicker{t: time.NewTicker(d)}
}

// FakeClock is a manually-advanced Clock for tests.
type FakeClock struct {
	mu      sync.Mutex
	now     time.Time
	timers  []*fakeTimer
	tickers []*fakeTicker
}

// NewFakeClock creates a FakeClock starting at start (UTC).
func NewFakeClock(start time.Time) *FakeClock {
	return &FakeClock{now: start.UTC()}
}

// Now returns the fake clock's current time.
func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

type fakeTimer struct {
	clock   *FakeClock
	due     time.Time
	fn      func()
	stopped bool
	fired   bool
}

func (t *fakeTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	wasActive := !t.stopped && !t.fired
	t.stopped = true
	return wasActive
}

// AfterFunc schedules f at now+d.
func (c *FakeClock) AfterFunc(d time.Duration, f func()) Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeTimer{clock: c, due: c.now.Add(d), fn: f}
	c.timers = append(c.timers, t)
	return t
}

type fakeTicker struct {
	clock   *FakeClock
	period  time.Duration
	next    time.Time
	ch      chan time.Time
	stopped bool
}

func (t *fakeTicker) Stop() {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	t.stopped = true
}

func (t *fakeTicker) C() <-chan time.Time { return t.ch }

// NewTicker creates a fake periodic ticker.
func (c *FakeClock) NewTicker(d time.Duration) Ticker {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d <= 0 {
		d = time.Millisecond
	}
	t := &fakeTicker{
		clock:  c,
		period: d,
		next:   c.now.Add(d),
		ch:     make(chan time.Time, 16),
	}
	c.tickers = append(c.tickers, t)
	return t
}

// Advance moves the fake clock forward by d and fires due timers/tickers.
// Callbacks run after the clock lock is released so they may read Now().
func (c *FakeClock) Advance(d time.Duration) {
	if d < 0 {
		d = 0
	}
	c.mu.Lock()
	target := c.now.Add(d)
	var callbacks []func()
	var tickEvents []struct {
		ticker *fakeTicker
		at     time.Time
	}
	// Fire timers in chronological order; timers may schedule new timers.
	for {
		var next *fakeTimer
		for _, t := range c.timers {
			if t.stopped || t.fired || t.due.After(target) {
				continue
			}
			if next == nil || t.due.Before(next.due) {
				next = t
			}
		}
		if next == nil {
			break
		}
		next.fired = true
		// Move now to due time while running callback? Callback may inspect Now.
		nextTime := next.due
		c.now = nextTime
		fn := next.fn
		callbacks = append(callbacks, fn)
	}
	c.now = target
	// Tick events for all active tickers up to target (bounded).
	for _, t := range c.tickers {
		if t.stopped {
			continue
		}
		count := 0
		for !t.next.After(target) && count < 1024 {
			tickEvents = append(tickEvents, struct {
				ticker *fakeTicker
				at     time.Time
			}{ticker: t, at: t.next})
			t.next = t.next.Add(t.period)
			count++
		}
	}
	c.mu.Unlock()

	for _, cb := range callbacks {
		if cb != nil {
			cb()
		}
	}
	for _, ev := range tickEvents {
		ev := ev
		select {
		case ev.ticker.ch <- ev.at:
		default:
		}
	}
}
