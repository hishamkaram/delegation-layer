package startupstatus

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// RequireJoinable decides whether the latest recorded startup can be the one
// that occupies the owner lock. Busy observers read canonical evidence only: an
// occupied descriptor never revives a settled startup, an expired unassumed one
// or one from an earlier boot, and grants no fresh Start.
func RequireJoinable(ctx context.Context, store *taskdir.ReadOnlyStore, pin taskdir.RootPin, intent infrastartup.StartupIntent, bootID string) (startupsettlement.Evidence, error) {
	return requireJoinable(ctx, startupread.Passive(store), store.ReadInfrastructureRecordContext, pin, intent, bootID)
}

type recordReader func(ctx context.Context, name string) ([]byte, error)

func requireJoinable(ctx context.Context, reader startupread.OwnerReader, settlements recordReader, pin taskdir.RootPin, intent infrastartup.StartupIntent, bootID string) (startupsettlement.Evidence, error) {
	if err := startupsettlement.ValidateBoot(intent, pin, bootID); err != nil {
		return startupsettlement.Evidence{}, err
	}
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		return startupsettlement.Evidence{}, err
	}
	listed, err := startupsettlement.ValidateInventory(ctx, reader, pin, reference)
	if err != nil {
		return startupsettlement.Evidence{}, err
	}
	// The settlement is written last and binds the evidence before it, so it is
	// read first: evidence read after it can only be as complete or more.
	settlement, settlementErr := settlements(ctx, recordpath.SettlementName(intent.Sequence))
	evidence, err := startupsettlement.Load(ctx, reader, pin, reference)
	if err != nil {
		return startupsettlement.Evidence{}, err
	}
	if settlementErr == nil {
		return evidence, requireValidSettlement(evidence, settlement)
	}
	if !task.RecordAbsent(settlementErr) {
		return evidence, settlementErr
	}
	if listed {
		return evidence, prooferr.Classify(task.ErrEvidenceFault, settlementErr)
	}
	if bootid.Compare(intent.Inputs.BootID, bootID) == bootid.Different {
		return evidence, task.ErrLockBusy
	}
	if evidence.Assumption == nil {
		expired, expireErr := intent.Expired(time.Now())
		if expireErr != nil {
			return evidence, expireErr
		}
		if expired {
			return evidence, task.ErrLockBusy
		}
	}
	return evidence, nil
}

// requireValidSettlement never returns nil: a settled startup is over, and a
// settlement that does not fit its evidence is a fault.
func requireValidSettlement(evidence startupsettlement.Evidence, data []byte) error {
	var record startupsettlement.Record
	if err := controlrecord.DecodeStrict(data, &record); err != nil {
		return err
	}
	if err := evidence.Validate(record); err != nil {
		return err
	}
	return task.ErrLockBusy
}

// MatchPending accepts only the same immutable purpose and selected launch context.
func MatchPending(intent infrastartup.StartupIntent, initial infrastartup.InitialOperation, selected infralaunch.LaunchContext) error {
	if intent.Inputs.Kind != infrastartup.StartupRootOwner {
		return infraorigin.ErrIdentity
	}
	digest, err := selected.Digest()
	if err != nil {
		return err
	}
	if intent.Inputs.Context.SHA256 != digest || intent.Inputs.Initial != initial.Normalized() {
		return task.ErrLockBusy
	}
	return nil
}

// ContactReference identifies the original published owner only while its
// exact incarnation is present. The caller still has to recheck both roots.
func ContactReference(intent infrastartup.StartupIntent, evidence startupsettlement.Evidence) (infrastartup.StartupReference, error) {
	var zero infrastartup.StartupReference
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		return zero, err
	}
	if evidence.Assumption == nil || evidence.Publication == nil {
		return zero, task.ErrLockBusy
	}
	process, err := evidence.Assumption.Process.Reference()
	if err != nil {
		return zero, err
	}
	present, err := processwatch.ProcessPresent(process)
	if err != nil {
		return zero, err
	}
	if !present {
		return zero, task.ErrLockBusy
	}
	return reference, nil
}
