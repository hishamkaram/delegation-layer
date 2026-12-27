// Package responseclock runs a bounded command observation without letting host
// speed decide its outcome.
package responseclock

import (
	"testing"
	"testing/synctest"
	"time"
)

// Run calls observe on a synctest clock set to the host's current time, so
// deadlines in existing records keep their meaning. These observations have a
// second or less to finish. The bubble's clock advances only while every
// goroutine is durably blocked, so a slow host cannot spend that time on
// record I/O, while an observation that waits still runs out of it.
func Run[T any](t *testing.T, observe func() T) T {
	t.Helper()
	// Compare wall time only; the bubble has its own monotonic clock.
	now := time.Now().Round(0)
	var result T
	synctest.Test(t, func(*testing.T) {
		time.Sleep(time.Until(now))
		result = observe()
	})
	return result
}
