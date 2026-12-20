// Package waitbirth compares a daemon incarnation with existing registrations.
package waitbirth

import (
	"context"
	"errors"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/waitcustody"
)

// Candidate is a read-only snapshot for one PID. Only the resident registry
// owns the registration and only the original daemon starter completes Done.
type Candidate struct {
	Done  <-chan struct{}
	Birth func() (processidentity.ProcessRef, bool, error)
}

// The immutable getter runs outside the registry and entry mutexes. Only a
// matching exact birth with its actual Wait still open can satisfy this read.
func Require(expected processidentity.ProcessRef, candidates []Candidate) error {
	var failure error
	pending := false
	for _, candidate := range candidates {
		observed, ready, err := candidate.Birth()
		if err != nil {
			failure = errors.Join(failure, err)
			continue
		}
		if !ready {
			pending = true
			continue
		}
		same, compareErr := processidentity.SameProcess(observed, expected)
		if compareErr != nil {
			failure = errors.Join(failure, compareErr)
			continue
		}
		if same {
			select {
			case <-candidate.Done:
			default:
				return nil
			}
		}
	}
	if failure != nil {
		return errors.Join(waitcustody.ErrDaemonWaitCustody, failure)
	}
	if pending {
		return infraprotocol.ErrOwnerBusy
	}
	return waitcustody.ErrDaemonWaitCustody
}

// Observe may report a completed registration. Unlike Require it must also
// account for legacy registrations without birth evidence and honor cancellation.
func Observe(ctx context.Context, expected processidentity.ProcessRef, candidates []Candidate) (bool, bool, error) {
	var uncertain error
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return false, false, err
		}
		if candidate.Birth == nil {
			uncertain = errors.Join(uncertain, waitcustody.ErrDaemonWaitCustody)
			continue
		}
		birth, ready, err := candidate.Birth()
		if err != nil {
			uncertain = errors.Join(uncertain, waitcustody.ErrDaemonWaitCustody, err)
			continue
		}
		if !ready {
			uncertain = errors.Join(uncertain, infraprotocol.ErrOwnerPending)
			continue
		}
		same, err := processidentity.SameProcess(birth, expected)
		if err != nil {
			return false, false, err
		}
		if same {
			select {
			case <-candidate.Done:
				return true, true, nil
			default:
				return true, false, nil
			}
		}
	}
	return false, false, errors.Join(uncertain, ctx.Err())
}
