package startupstatus

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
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

// Busy observers read canonical evidence only; an occupied descriptor never
// revives a settled or expired unassumed attempt and grants no fresh Start.
func RequireJoinable(ctx context.Context, store *taskdir.ReadOnlyStore, pin taskdir.RootPin, intent infrastartup.StartupIntent) (startupsettlement.Evidence, error) {
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		return startupsettlement.Evidence{}, err
	}
	reader := startupread.Passive(store)
	listed, err := startupsettlement.ValidateInventory(ctx, reader, pin, reference)
	if err != nil {
		return startupsettlement.Evidence{}, err
	}
	evidence, err := startupsettlement.Load(ctx, reader, pin, reference)
	if err != nil {
		return startupsettlement.Evidence{}, err
	}
	data, err := store.ReadInfrastructureRecordContext(ctx, recordpath.SettlementName(intent.Sequence))
	if err == nil {
		var record startupsettlement.Record
		if err = controlrecord.DecodeStrict(data, &record); err != nil {
			return evidence, err
		}
		if err = evidence.Validate(record); err != nil {
			return evidence, err
		}
		return evidence, task.ErrLockBusy
	}
	if !task.RecordAbsent(err) {
		return evidence, err
	}
	if listed {
		return evidence, prooferr.Classify(task.ErrEvidenceFault, err)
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
