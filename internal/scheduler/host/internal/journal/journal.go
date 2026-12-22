package journal

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type recordSource interface {
	ReadSchedulerHostRecordContext(context.Context, string) ([]byte, error)
}

type recordReader interface {
	recordSource
	SchedulerHostRecordNamesContext(context.Context) ([]string, error)
}

type epochProofReader interface {
	recordReader
	StopReader
}

// Publish preserves every original fault. Matching readback must also
// repeat the canonical durability barrier before the caller can acknowledge a
// committed stop. It never interprets an unreadable/conflicting record as absent.
func Publish[T Epoch | Stop | Attempt | Closed | ForegroundDone | replacement](ctx context.Context, control *taskdir.ControlDir, name string, record T) (bool, error) {
	_, err := control.PutContext(ctx, name, record)
	if err == nil {
		return true, nil
	}
	// The winner must hold exactly this record's bytes, proven durable.
	verifyErr := control.WithLock(context.WithoutCancel(ctx), func(tx *taskdir.ControlTransaction) error {
		return tx.Verify(name, record)
	})
	return verifyErr == nil, errors.Join(err, verifyErr)
}

func ReadLatest(ctx context.Context, reader recordReader, rootID string) (Epoch, bool, error) {
	epoch, _, present, err := readLatestRecord(ctx, reader, rootID)
	return epoch, present, err
}

// readLatestRecord also returns the exact bytes read, for a caller that
// proves them durable before it acts on the epoch.
func readLatestRecord(ctx context.Context, reader recordReader, rootID string) (Epoch, []byte, bool, error) {
	names, err := reader.SchedulerHostRecordNamesContext(ctx)
	if task.RecordAbsent(err) {
		return Epoch{}, nil, false, nil
	}
	if err != nil {
		return Epoch{}, nil, false, err
	}
	sequence, err := latestSequence(names)
	if err != nil || sequence == 0 {
		return Epoch{}, nil, false, err
	}
	data, err := reader.ReadSchedulerHostRecordContext(ctx, EpochName(sequence))
	if err != nil {
		return Epoch{}, nil, false, prooferr.Classify(task.ErrEvidenceFault, err)
	}
	var epoch Epoch
	if err = controlrecord.DecodeStrict(data, &epoch); err != nil {
		return Epoch{}, nil, false, err
	}
	if epoch.Sequence != sequence {
		return Epoch{}, nil, false, protocol.ErrIdentity
	}
	if err = epoch.Validate(rootID); err != nil {
		return Epoch{}, nil, false, err
	}
	return epoch, data, true, nil
}

func NextSequence(ctx context.Context, control *taskdir.ControlDir) (uint64, error) {
	// The next epoch is numbered after the latest one, so that record is
	// read in a proving transaction. A listing alone proves nothing.
	run := func(read func(*taskdir.ControlTransaction) error) error { return control.WithLock(ctx, read) }
	sequence, err := taskdir.ControlValue(run, func(tx *taskdir.ControlTransaction) (uint64, error) {
		names, err := tx.RecordNames()
		if err != nil {
			return 0, err
		}
		sequence, err := latestSequence(names)
		if err != nil {
			// The verdict is decided from a listed name that a crash could
			// still remove, so it stands only over a proven listing.
			return 0, tx.Refuse(err)
		}
		if sequence == 0 {
			return 0, nil
		}
		var latest Epoch
		return sequence, tx.Read(EpochName(sequence), &latest)
	})
	if err != nil {
		return 0, err
	}
	if sequence == ^uint64(0) {
		return 0, fmt.Errorf("scheduler host generation exhausted")
	}
	return sequence + 1, nil
}

// ReadLatestForStop proves the exact bytes that selected the managed endpoint.
// A foreground host is observed only, and receives no stop request.
func ReadLatestForStop(ctx context.Context, reader epochProofReader, rootID string) (Epoch, bool, error) {
	epoch, data, present, err := readLatestRecord(ctx, reader, rootID)
	if err != nil || !present || epoch.Kind == Foreground {
		return epoch, present, err
	}
	if err = reader.VerifySchedulerHostRecordContext(ctx, EpochName(epoch.Sequence), data); err != nil {
		return Epoch{}, false, err
	}
	return epoch, true, nil
}
