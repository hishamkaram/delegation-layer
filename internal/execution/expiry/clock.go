package expiry

import (
	"time"
)

// Clock supplies monotonic in-memory launch timing. Wall times are evidence only.
type Clock interface {
	Now() time.Time
	NewTimer(time.Duration) Timer
}

type Timer interface {
	C() <-chan time.Time
	Stop() bool
}

type RealClock struct{}

func (RealClock) Now() time.Time                 { return time.Now() }
func (RealClock) NewTimer(d time.Duration) Timer { return realTimer{time.NewTimer(d)} }

type realTimer struct{ timer *time.Timer }

func (t realTimer) C() <-chan time.Time { return t.timer.C }
func (t realTimer) Stop() bool          { return t.timer.Stop() }

// InactiveTimer never fires. It disables expiry or inbox polling.
type InactiveTimer struct{}

func (InactiveTimer) C() <-chan time.Time { return nil }
func (InactiveTimer) Stop() bool          { return false }
