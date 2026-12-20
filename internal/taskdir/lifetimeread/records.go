package lifetimeread

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Reader supplies validated records. Closure policy belongs to
// lifetimeclosure.ResolveLifetimeClosure, not to individual storage or operation families.
type Reader interface {
	ReadLifetimeIntentContext(context.Context) (*lifetimerecord.LifetimeIntentRecord, error)
	ReadLifetimeRegistrationContext(context.Context) (*lifetimerecord.LifetimeRegistrationRecord, error)
	ReadLifetimeWorkerContext(context.Context) (*lifetimerecord.LifetimeWorkerRecord, error)
	ReadLifetimeWorkerWaitContext(context.Context) (*lifetimerecord.LifetimeWorkerWaitRecord, error)
	ReadLifetimeLaunchesContext(context.Context) ([]lifetimerecord.LifetimeLaunchRecord, error)
	ReadLifetimeTerminationContext(context.Context) (*lifetimerecord.LifetimeTerminationRecord, error)
}

// LoadEvidence reads the complete durable evidence without
// inferring process absence or performing recovery. Transition callers retain
// their existing lifetime-owner lease around this read and any following write.
func LoadEvidence(ctx context.Context, records Reader) (lifetimeclosure.LifetimeEvidence, error) {
	evidence, err := LoadRecords(ctx, records)
	if err != nil {
		return evidence, err
	}
	if _, err = lifetimeclosure.ResolveLifetimeClosure(evidence); err != nil {
		return evidence, err
	}
	return evidence, nil
}

// LoadRecords reads every lifetime record without judging the
// closure they form. The completion is read before its dependencies.
func LoadRecords(ctx context.Context, records Reader) (lifetimeclosure.LifetimeEvidence, error) {
	if ctx == nil {
		return lifetimeclosure.LifetimeEvidence{}, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return lifetimeclosure.LifetimeEvidence{}, err
	}
	completion, err := optionalLifetimeEvidenceRecord(records.ReadLifetimeWorkerWaitContext(ctx))
	if err != nil {
		return lifetimeclosure.LifetimeEvidence{}, err
	}
	evidence, err := LoadDependencies(ctx, records)
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		// Records read before a failed proof are not shown durable; none is
		// returned beside the uncertainty. Other failures keep the records
		// read so far for their diagnostics.
		return lifetimeclosure.LifetimeEvidence{}, err
	}
	if err != nil {
		return evidence, err
	}
	evidence.WorkerWait = completion
	return evidence, nil
}

func Empty(evidence lifetimeclosure.LifetimeEvidence) bool {
	return evidence.Intent == nil && evidence.Registration == nil && evidence.Worker == nil &&
		evidence.WorkerWait == nil && evidence.Termination == nil && len(evidence.Launches) == 0
}

func LoadDependencies(ctx context.Context, records Reader) (lifetimeclosure.LifetimeEvidence, error) {
	var evidence lifetimeclosure.LifetimeEvidence
	if ctx == nil {
		return evidence, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return evidence, err
	}
	var err error
	// Read dependents before their immutable prerequisites. The transition owner
	// fences launches before termination and registration after absence. A read
	// may miss a newer completion, but cannot combine it with older dependencies.
	evidence.Termination, err = optionalLifetimeEvidenceRecord(records.ReadLifetimeTerminationContext(ctx))
	if err != nil {
		return evidence, err
	}
	evidence.Launches, err = records.ReadLifetimeLaunchesContext(ctx)
	if task.RecordAbsent(err) {
		err = nil
	}
	if err != nil {
		return evidence, err
	}
	evidence.Worker, err = optionalLifetimeEvidenceRecord(records.ReadLifetimeWorkerContext(ctx))
	if err != nil {
		return evidence, err
	}
	evidence.Registration, err = optionalLifetimeEvidenceRecord(records.ReadLifetimeRegistrationContext(ctx))
	if err != nil {
		return evidence, err
	}
	evidence.Intent, err = optionalLifetimeEvidenceRecord(records.ReadLifetimeIntentContext(ctx))
	return evidence, err
}

type lifetimeEvidenceRecord interface {
	*lifetimerecord.LifetimeIntentRecord | *lifetimerecord.LifetimeRegistrationRecord | *lifetimerecord.LifetimeWorkerRecord |
		*lifetimerecord.LifetimeWorkerWaitRecord | *lifetimerecord.LifetimeTerminationRecord
}

func optionalLifetimeEvidenceRecord[T lifetimeEvidenceRecord](record T, err error) (T, error) {
	if task.RecordAbsent(err) {
		return nil, nil
	}
	return record, err
}
