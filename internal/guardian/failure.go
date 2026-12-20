package guardian

import (
	"errors"
)

const lifetimeTerminationProofAttempts = 3

var (
	errLifetimeGuardianOrder         = errors.New("task lifetime guardian: invalid message order")
	errLifetimeGuardianLaunchRecord  = errors.New("task lifetime guardian: launch record is not durable")
	errLifetimeGuardianWorkerLost    = errors.New("task lifetime guardian: worker lost")
	errLifetimeGuardianDeadline      = errors.New("task lifetime guardian: deadline reached")
	errLifetimeGuardianStopRequested = errors.New("task lifetime guardian: stop requested")
)
