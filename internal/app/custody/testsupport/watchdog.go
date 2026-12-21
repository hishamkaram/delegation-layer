package testsupport

import (
	"errors"
	"time"
)

// Watchdog bounds one step that must not wait for the blocked custody
// phase. It only escapes a hang: firing is a test failure, never ordering, and
// never permission to abandon work that is still running.
const Watchdog = 30 * time.Second

var ErrWatchdog = errors.New("composed test watchdog fired")
