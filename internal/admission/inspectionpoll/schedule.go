// Package inspectionpoll owns inspection observation cadence and retry policy.
// Its caller reads the clock, waits, and performs all supervisor operations.
package inspectionpoll

import (
	"time"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

const (
	Interval              = 200 * time.Millisecond
	terminalEventWatchdog = 5 * time.Second
)

// Schedule limits targeted queue reads while local proof remains
// observable on every admission tick. Completion can prompt one extra read;
// it never substitutes for an independently observed worker exit.
type Schedule struct {
	nextWatchdog     time.Time
	completionSeen   bool
	callbackExpected bool
	callbackPending  bool
	lastStatusErr    error
}

// WithTerminalEvents initializes a schedule when the supervisor supports
// callbacks. Unknown registration permits checking the hint but keeps the
// ordinary watchdog. A known missing registration disables the hint entirely.
func WithTerminalEvents(registrationKnown, registered bool) Schedule {
	return Schedule{
		callbackExpected: registrationKnown && registered,
		callbackPending:  !registrationKnown || registered,
	}
}

// AwaitingEvent reports whether a terminal hint can still prompt a status read.
func (schedule *Schedule) AwaitingEvent() bool {
	return schedule.callbackPending
}

func (schedule *Schedule) Due(now time.Time, completed bool) bool {
	prompt := completed && !schedule.completionSeen && !schedule.callbackExpected
	schedule.completionSeen = schedule.completionSeen || completed
	if !schedule.nextWatchdog.IsZero() && now.Before(schedule.nextWatchdog) && !prompt {
		return false
	}
	schedule.nextWatchdog = now.Add(schedule.watchdog())
	return true
}

// EventHandled latches the single hint and starts a fresh watchdog window.
func (schedule *Schedule) EventHandled(now time.Time, completed bool) {
	schedule.callbackPending = false
	schedule.completionSeen = schedule.completionSeen || completed
	schedule.nextWatchdog = now.Add(schedule.watchdog())
}

func (schedule *Schedule) watchdog() time.Duration {
	if schedule.callbackExpected {
		return terminalEventWatchdog
	}
	return supervisortimeout.InspectionStatusWatchdog
}

func (schedule *Schedule) RememberRetry(err error) bool {
	retryErr := RetryCause(err)
	if retryErr == nil {
		return false
	}
	schedule.lastStatusErr = retryErr
	return true
}

// Expired retains the last transient control error beside deadline expiry.
func (schedule *Schedule) Expired() error {
	return prooferr.Classify(inspectioncontract.ErrAdmissionExpired, schedule.lastStatusErr)
}
