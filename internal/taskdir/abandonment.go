package taskdir

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/lockcontention"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stopinventory"
)

// FenceUnlaunchedTaskContext closes admission only after the caller has excluded
// all earlier Dispatch/control invocations. Storage owns every remaining fact:
// admission, lifetime and run leases span eligibility, refusal write and proof.
// No submission, native lifetime, provider start or terminal record is created.
func (td *TaskDir) FenceUnlaunchedTaskContext(ctx context.Context) (proven bool, referenceSHA256 string, resultErr error) {
	defer func() {
		if resultErr != nil {
			proven, referenceSHA256 = false, ""
		}
	}()
	if td == nil {
		return false, "", task.ErrInvalidPermit
	}
	if err := persisttime.Err(ctx); err != nil {
		return false, "", err
	}
	if err := td.store.maintLock.LockSHNonblockingContext(ctx); err != nil {
		return false, "", err
	}
	defer func() { resultErr = errors.Join(resultErr, td.store.maintLock.Unlock()) }()
	if err := td.admissionLock.LockEXNonblockingContext(ctx); err != nil {
		if lockcontention.Only(err) {
			return false, "", nil
		}
		return false, "", err
	}
	defer func() { resultErr = errors.Join(resultErr, td.admissionLock.Unlock()) }()
	owner, err := td.TryAcquireLifetimeOwnerContext(ctx)
	if owner != nil {
		defer func() { resultErr = owner.ReleaseWithError(resultErr) }()
	}
	if !lifetimeOwnerCleanupFault(err) && lockcontention.Only(err) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	return td.withUnlaunchedTaskRunLockContext(ctx, fenceUnlaunched)
}

func (td *TaskDir) recordAutomaticAbandonmentContext(ctx context.Context) error {
	id := taskdigest.ComputeSHA256([]byte(stoprecord.StopCauseAutomaticAbandonment + ":" + td.TaskID))[:32]
	candidate, err := td.newStopRequestContext(ctx, id, stoprecord.StopCauseAutomaticAbandonment, time.Time{})
	if err != nil {
		return err
	}
	if err = td.store.mkdirContext(ctx, filepath.Join(td.Dir, "stop"), td.store.faultInjector); err != nil {
		return err
	}
	name := filepath.Join("stop", id+stopinventory.RequestSuffix)
	readSame := func() (bool, error) {
		winner, readErr := td.ReadStopRequest(id)
		return readErr == nil && reflect.DeepEqual(candidate, winner), readErr
	}
	writeErr := td.recordSameContext(ctx, name, candidate, readSame)
	same, readErr := readSame()
	if task.RecordAbsent(readErr) && writeErr != nil {
		// One bounded replay uses the exact original candidate. A second failure
		// stays unresolved and never authorizes a replacement.
		writeErr = errors.Join(writeErr, td.recordSameContext(ctx, name, candidate, readSame))
		same, readErr = readSame()
	}
	if readErr != nil {
		return errors.Join(writeErr, readErr)
	}
	// The winner is proven before either verdict. A proven different winner
	// keeps the losing write's own causes beside its mismatch.
	return errors.Join(writeErr, td.acknowledgeSame(name, same), ctx.Err())
}
