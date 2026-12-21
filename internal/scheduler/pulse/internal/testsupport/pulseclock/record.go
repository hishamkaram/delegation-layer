package pulseclock

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/jonboulle/clockwork"
)

type Wall struct {
	clockwork.Clock
	shift atomic.Int64
}

func (c *Wall) Shift(delta time.Duration) { c.shift.Store(int64(delta)) }
func (c *Wall) Now() time.Time            { return c.Clock.Now().Add(time.Duration(c.shift.Load())) }

func (c *Wall) Since(instant time.Time) time.Duration { return c.Now().Sub(instant) }

func (c *Wall) Until(instant time.Time) time.Duration { return instant.Sub(c.Now()) }

type Timer struct {
	clockwork.Timer
	Duration time.Duration
	Stopped  chan struct{}
	once     sync.Once
}

func (t *Timer) Stop() bool {
	stopped := t.Timer.Stop()
	t.once.Do(func() { close(t.Stopped) })
	return stopped
}

type Recorder struct {
	clockwork.Clock
	Armed chan *Timer
}

func (c *Recorder) AfterFunc(duration time.Duration, callback func()) clockwork.Timer {
	timer := &Timer{
		Timer: c.Clock.AfterFunc(duration, callback), Duration: duration, Stopped: make(chan struct{}),
	}
	c.Armed <- timer
	return timer
}
