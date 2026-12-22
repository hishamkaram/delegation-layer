package taskdir

// Root context reconciliation stays with Store's retained root and maintenance
// authority. Task owns pure data validity; the caller owns runtime quiescence.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrootbinding "github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/roothistory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootbinding"
)

var ErrRootContextNotRequired = prooferr.NewVerdict("saved root context already matches without reconciliation")

// RootContextReconciliationGate belongs to this consumer. The application must
// exclude runtime admission and all pending lifecycle transitions throughout fn.
// It synchronously calls fn once and joins its exclusions before returning.
// Its bootstrap exclusion is acquired before Store takes maintenance EX.
type RootContextReconciliationGate interface {
	WithQuiescentRoot(context.Context, RootPin, func(context.Context) error) error
}

type rootContextSnapshot struct {
	result  rootbinding.Reconciliation
	pin     RootPin
	record  *rootrecord.RootRecord
	data    []byte
	history []roothistory.Entry
}

func (s *Store) readRootContextRecord(ctx context.Context) (*rootrecord.RootRecord, []byte, error) {
	data, err := s.readBytesContext(ctx, filepath.Join(s.Root, "root.json"), controlrecord.MaxControlRecordSize)
	if err != nil {
		return nil, nil, err
	}
	record, err := rootbinding.Decode(data)
	if err != nil {
		return nil, nil, err
	}
	if record.RootID != s.RootID {
		return nil, nil, taskfault.ErrIdentityMismatch
	}
	return record, data, nil
}

// PrepareRootContextReconciliation reads existing metadata only. It creates no
// locks and performs no barriers, repairs or writes. Confirmation rechecks it.
func (r *ReadOnlyStore) PrepareRootContextReconciliation(ctx context.Context, expectedToken string, origin taskrootbinding.RootContextCoordinates) (rootbinding.Reconciliation, error) {
	if r == nil || r.store == nil {
		return rootbinding.Reconciliation{}, os.ErrInvalid
	}
	snapshot, err := r.store.prepareRootContextReconciliation(ctx, expectedToken, origin)
	return snapshot.result, err
}

// RootContextOrigin reads a binding's original preimage, or recognizes a legacy
// token that already matches this acquisition. A changed legacy token still
// needs historical evidence. This does not adopt an old acquisition as current.
func (r *ReadOnlyStore) RootContextOrigin(ctx context.Context, expectedToken string) (origin taskrootbinding.RootContextCoordinates, found bool, resultErr error) {
	if err := taskdigest.ValidateSHA256(expectedToken); err != nil {
		return origin, false, err
	}
	if r == nil || r.store == nil {
		return origin, false, os.ErrInvalid
	}
	s := r.store
	pin, err := s.PinRootContext(ctx)
	if err != nil {
		return origin, false, err
	}
	record, _, err := s.readRootContextRecord(ctx)
	if err != nil {
		return origin, false, err
	}
	origin = rootbinding.Coordinates(pin)
	origin.Device = pin.UpgradeDevice()
	if record.ContextBinding != nil {
		origin = record.ContextBinding.Origin
	} else {
		currentToken, tokenErr := taskrootbinding.ConnectorRootToken(pin.RootID(), origin)
		if tokenErr != nil {
			return origin, false, tokenErr
		}
		if currentToken != expectedToken {
			return taskrootbinding.RootContextCoordinates{}, false, nil
		}
	}
	if err = rootbinding.ValidatePreimage(pin, record, expectedToken, origin); err != nil {
		return origin, false, err
	}
	current, err := s.PinRootContext(ctx)
	if err != nil {
		return origin, false, err
	}
	if !pin.Equal(current) {
		return origin, false, taskfault.ErrIdentityMismatch
	}
	return origin, true, ctx.Err()
}

func (s *Store) prepareRootContextReconciliation(ctx context.Context, expectedToken string, origin taskrootbinding.RootContextCoordinates) (rootContextSnapshot, error) {
	pin, err := s.PinRootContext(ctx)
	if err != nil {
		return rootContextSnapshot{}, err
	}
	record, data, err := s.readRootContextRecord(ctx)
	if err != nil {
		return rootContextSnapshot{}, err
	}
	if err = rootbinding.ValidatePreimage(pin, record, expectedToken, origin); err != nil {
		return rootContextSnapshot{}, err
	}
	if record.ContextBinding == nil {
		current := rootbinding.Coordinates(pin)
		current.Device = pin.UpgradeDevice()
		if origin == current {
			return rootContextSnapshot{}, ErrRootContextNotRequired
		}
		// A supervisor-only upgrade may predate discovery of a custom
		// profile. Its volume proof cannot replace a historical SDK token.
		// Apply the same history, challenge and quiescence checks below.
	}
	if err = s.refuseRootContextStages(ctx, s.Root); err != nil {
		return rootContextSnapshot{}, err
	}
	result := rootbinding.Prepare(pin, origin, expectedToken, data)
	history, err := s.rootContextHistory(ctx, expectedToken)
	if err != nil {
		return rootContextSnapshot{}, err
	}
	result.HistorySHA256 = history.digest
	result.TaskRequests, result.InspectionRequests = history.tasks, history.inspections
	if err = result.BindHistory(pin, record); err != nil {
		return rootContextSnapshot{}, err
	}
	return rootContextSnapshot{result: result, pin: pin, record: record, data: data, history: history.entries}, ctx.Err()
}

// ConfirmRootContextReconciliation adopts exactly the prepared physical root.
// offlineConfirmed attests closure of external writers; gate independently
// excludes runtime transitions and remains held through durable publication.
func (s *Store) ConfirmRootContextReconciliation(ctx context.Context, expectedToken string, origin taskrootbinding.RootContextCoordinates, challenge string, offlineConfirmed bool, gate RootContextReconciliationGate) (result rootbinding.Reconciliation, resultErr error) {
	if !offlineConfirmed {
		return result, errors.New("offline reconciliation attestation required: stop old writers and frontends and attest no other live copy")
	}
	if gate == nil {
		return result, errors.New("root context reconciliation requires a runtime quiescence gate")
	}
	if err := taskdigest.ValidateSHA256(challenge); err != nil {
		return result, err
	}
	pin, err := s.PinRootContext(ctx)
	if err != nil {
		return result, err
	}
	entered := false
	resultErr = gate.WithQuiescentRoot(ctx, pin, func(gated context.Context) (operationErr error) {
		if entered {
			return fmt.Errorf("%w: reconciliation gate entered more than once", task.ErrInvariantFault)
		}
		entered = true
		if err := s.maintLock.LockEXNonblockingContext(gated); err != nil {
			return err
		}
		defer s.finishConnectorMaintenance(&operationErr)
		snapshot, err := s.prepareRootContextReconciliation(gated, expectedToken, origin)
		if err != nil {
			return err
		}
		if !pin.Equal(snapshot.pin) || challenge != snapshot.result.Challenge {
			return fmt.Errorf("%w: reconciliation challenge is stale", task.ErrRequestConflict)
		}
		if err = s.proveRootContextInputs(gated, snapshot.history, snapshot.result.AlreadyReconciled); err != nil {
			return err
		}
		result = snapshot.result
		if result.AlreadyReconciled {
			return s.barrierRootContextRecord(snapshot.data, "root context record durability")
		}
		return s.commitRootContextReconciliation(gated, expectedToken, snapshot)
	})
	if resultErr == nil && !entered {
		resultErr = fmt.Errorf("%w: reconciliation gate omitted the commit scope", task.ErrInvariantFault)
	}
	if resultErr != nil {
		return rootbinding.Reconciliation{}, prooferr.JoinOutcome(resultErr)
	}
	return result, nil
}

func (s *Store) commitRootContextReconciliation(ctx context.Context, expectedToken string, snapshot rootContextSnapshot) error {
	data, err := snapshot.result.Replacement(snapshot.pin, snapshot.record, time.Now)
	if err != nil {
		return err
	}
	return s.replaceRootContextRecord(ctx, expectedToken, snapshot, data)
}
