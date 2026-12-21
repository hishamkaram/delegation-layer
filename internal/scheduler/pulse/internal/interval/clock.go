package interval

import (
	"time"

	"github.com/jonboulle/clockwork"
)

// Clock owns a single anchor and derives its synthetic wall time from
// monotonic elapsed time. Since and Until must use that same domain: GoCron's
// location conversion strips monotonic readings from its appointment values.
// Embedded duration timers use native monotonic waits, independent of wall
// changes. Their channel timestamps are not calendar inputs to GoCron.
type Clock struct {
	clockwork.Clock
	anchor  time.Time
	elapsed func(time.Time) time.Duration
}

func New(source clockwork.Clock, anchor time.Time, elapsed func(time.Time) time.Duration) Clock {
	return Clock{Clock: source, anchor: anchor, elapsed: elapsed}
}
func System() Clock { return New(clockwork.NewRealClock(), time.Now(), time.Since) }

func (c Clock) Now() time.Time { return c.anchor.Add(c.elapsed(c.anchor)) }

func (c Clock) Since(instant time.Time) time.Duration { return c.Now().Sub(instant) }

func (c Clock) Until(instant time.Time) time.Duration { return instant.Sub(c.Now()) }
