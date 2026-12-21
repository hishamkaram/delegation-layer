package clockfixture

import (
	"sync"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
)

type (
	Manual struct {
		now   time.Time
		timer *manualTimer
	}
	manualTimer struct{ ch chan time.Time }
)

func (c Manual) Now() time.Time                      { return c.now }
func (c Manual) NewTimer(time.Duration) expiry.Timer { return c.timer }
func (t *manualTimer) C() <-chan time.Time           { return t.ch }
func (*manualTimer) Stop() bool                      { return true }

func NewManual() Manual {
	return Manual{now: time.Now(), timer: &manualTimer{ch: make(chan time.Time, 1)}}
}

type Advancing struct {
	mu    sync.Mutex
	now   time.Time
	timer *manualTimer
}

func NewAdvancing() *Advancing {
	return &Advancing{now: time.Now(), timer: &manualTimer{ch: make(chan time.Time, 1)}}
}

func (c *Advancing) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *Advancing) NewTimer(time.Duration) expiry.Timer { return c.timer }

func (c *Advancing) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type Counted struct {
	*Advancing
	timers int
}

func (c *Counted) NewTimer(d time.Duration) expiry.Timer {
	c.timers++
	return c.Advancing.NewTimer(d)
}

type Stepping struct {
	*Advancing
	stepAfterRead bool
}

func (c *Stepping) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now
	if c.stepAfterRead {
		c.now = c.now.Add(time.Minute)
		c.stepAfterRead = false
	}
	return now
}

func (c Manual) Tick(after time.Duration) { c.timer.ch <- c.now.Add(after) }
func (c *Manual) Advance(d time.Duration) { c.now = c.now.Add(d) }
func (c *Advancing) Tick()                { c.timer.ch <- c.Now() }
func (c *Counted) Timers() int            { return c.timers }
func (c *Stepping) StepAfterRead() {
	c.mu.Lock()
	c.stepAfterRead = true
	c.mu.Unlock()
}
