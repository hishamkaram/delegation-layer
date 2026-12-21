package pueue

import (
	"context"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/daemonsession"
)

// RuntimeSessionState is the read-only fact about which session runs the
// current private daemon. The zero value is no fact.
type RuntimeSessionState uint8

const (
	// RuntimeSessionUnknown means the daemon or its record could not be verified.
	RuntimeSessionUnknown RuntimeSessionState = iota
	// RuntimeSessionAbsent means no private daemon is running for the root.
	RuntimeSessionAbsent
	// RuntimeSessionUnrecorded means a verified daemon runs but no record
	// describes it, as for a daemon started by an earlier release or adopted.
	RuntimeSessionUnrecorded
	// RuntimeSessionRecorded means the record describes the verified live daemon.
	RuntimeSessionRecorded
)

// RuntimeSession is one passive observation. Session is meaningful only when
// State is RuntimeSessionRecorded.
type RuntimeSession struct {
	State   RuntimeSessionState
	Session macsession.Observation
}

// ObservePrivateRuntimeSession reports the session of the live private daemon
// without locks, writes, start or repair. An error accompanies an unknown state.
func ObservePrivateRuntimeSession(ctx context.Context, stateRoot string, options Options) (RuntimeSession, error) {
	target, err := ObservePrivateExecutionTarget(ctx, stateRoot, options)
	if err != nil {
		return RuntimeSession{}, err
	}
	switch target.State() {
	case ExecutionTargetAbsent:
		return RuntimeSession{State: RuntimeSessionAbsent}, nil
	case ExecutionTargetRunning:
		session, found, err := daemonsession.Match(stateRoot, target.PID(), target.StartToken())
		if err != nil {
			return RuntimeSession{}, err
		}
		if !found {
			return RuntimeSession{State: RuntimeSessionUnrecorded}, nil
		}
		return RuntimeSession{State: RuntimeSessionRecorded, Session: session}, nil
	case ExecutionTargetUnknown:
		return RuntimeSession{}, fmt.Errorf("%w: private daemon state is unknown", ErrExecutionTargetUnverified)
	}
	return RuntimeSession{}, fmt.Errorf("%w: unsupported private daemon state", ErrExecutionTargetUnverified)
}
