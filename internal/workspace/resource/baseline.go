package resource

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/baselinekey"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/gitbinding"
	obligationrecord "github.com/hishamkaram/delegation-layer/internal/workspace/resource/obligation"
)

// RecordTurnBaseline publishes one create-once prelaunch observation. It is
// accepted only while the exact reservation is open and its capture
// obligation names the same task subject; it never authorizes a launch.
func (r *Resource) RecordTurnBaseline(ctx context.Context, baseline capturecontract.TurnBaseline) error {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return err
	}
	if err := capturecontract.ValidateTurnBaseline(baseline, r.request.WorkspaceID, baseline.Sequence); err != nil {
		return err
	}
	return r.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := requireOpenTaskUseTx(tx, r.request.WorkspaceID, baseline.Sequence, baseline.Subject); err != nil {
			return err
		}
		source, err := readRequiredSourceTx(tx)
		if err != nil {
			return err
		}
		if err = gitbinding.MatchBase(baseline.BaseOID, baseline.ObjectFormat, source); err != nil {
			return tx.Refuse(err)
		}
		name := baselinekey.Name(baseline.Sequence)
		if _, err := tx.Put(name, baseline); err != nil {
			return err
		}
		return tx.Verify(name, baseline)
	})
}

// TurnBaseline reads the exact baseline for one reservation sequence. Only an
// authoritative absent read reports absence.
func (r *Resource) TurnBaseline(ctx context.Context, sequence uint64) (capturecontract.TurnBaseline, error) {
	if sequence == 0 {
		return capturecontract.TurnBaseline{}, taskfault.ErrIdentityMismatch
	}
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (capturecontract.TurnBaseline, error) {
		return readTurnBaselineTx(tx, r.request.WorkspaceID, sequence)
	})
}

// TurnBaselines enumerates every committed baseline for forget inventory.
// A family-shaped name that does not decode is an evidence fault.
func (r *Resource) TurnBaselines(ctx context.Context) ([]capturecontract.TurnBaseline, error) {
	baselines, err := wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) ([]capturecontract.TurnBaseline, error) {
		names, err := tx.RecordNames()
		if err != nil {
			return nil, err
		}
		var baselines []capturecontract.TurnBaseline
		for _, name := range names {
			sequence, family, parseErr := baselinekey.Parse(name)
			if parseErr != nil {
				return nil, tx.Refuse(parseErr)
			}
			if !family {
				continue
			}
			baseline, readErr := readTurnBaselineTx(tx, r.request.WorkspaceID, sequence)
			if readErr != nil {
				return nil, wrecord.Require(tx, readErr)
			}
			baselines = append(baselines, baseline)
		}
		return baselines, nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(baselines, func(first, second capturecontract.TurnBaseline) int {
		return cmp.Compare(first.Sequence, second.Sequence)
	})
	return baselines, nil
}

func requireOpenTaskUseTx(tx *taskdir.ControlTransaction, workspaceID string, sequence uint64, subject usecontract.Subject) error {
	if _, err := readReservationTx(tx, workspaceID, sequence); err != nil {
		return wrecord.Require(tx, err)
	}
	if _, err := readReservationClosedTx(tx, workspaceID, sequence); err == nil {
		return fmt.Errorf("%w: workspace reservation is closed", task.ErrInvalidPermit)
	} else if !task.RecordAbsent(err) {
		return err
	}
	var obligation usecontract.CaptureObligation
	name := obligationrecord.Name(sequence)
	if err := tx.Read(name, &obligation); err != nil {
		return wrecord.Require(tx, err)
	}
	if err := obligationrecord.Validate(obligation, workspaceID, sequence); err != nil {
		return wrecord.Refuse(tx, err)
	}
	if err := tx.Verify(name, obligation); err != nil {
		return err
	}
	if obligation.Subject != subject {
		return tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	return nil
}

func readTurnBaselineTx(tx *taskdir.ControlTransaction, workspaceID string, sequence uint64) (capturecontract.TurnBaseline, error) {
	var baseline capturecontract.TurnBaseline
	name := baselinekey.Name(sequence)
	if err := tx.Read(name, &baseline); err != nil {
		return capturecontract.TurnBaseline{}, wrecord.ClassifyRead(err)
	}
	if err := capturecontract.ValidateTurnBaseline(baseline, workspaceID, sequence); err != nil {
		return capturecontract.TurnBaseline{}, wrecord.Refuse(tx, err)
	}
	if err := tx.Verify(name, baseline); err != nil {
		return capturecontract.TurnBaseline{}, err
	}
	source, err := readRequiredSourceTx(tx)
	if err != nil {
		return capturecontract.TurnBaseline{}, err
	}
	if err = wrecord.Refuse(tx, gitbinding.MatchBase(baseline.BaseOID, baseline.ObjectFormat, source)); err != nil {
		return capturecontract.TurnBaseline{}, err
	}
	return baseline, nil
}
