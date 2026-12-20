package taskdir

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/startrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/startbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskinput"

	"golang.org/x/sys/unix"
)

func (td *TaskDir) PrepareStart(budget int64) (_ *StartPermit, resultErr error) {
	if err := td.store.maintLock.LockSHNonblocking(); err != nil {
		return nil, err
	}
	if err := td.runLock.LockEXNonblocking(); err != nil {
		return nil, errors.Join(err, td.store.maintLock.Unlock())
	}
	var project *ConnectorContextLease
	success := false
	defer func() {
		if !success {
			resultErr = errors.Join(resultErr, td.releaseStartPreparation(project))
		}
	}()
	req, _, specHash, metaHash, err := td.loadAndValidatePreparedSet()
	if err != nil {
		return nil, td.store.visibleRecordRefusal(td.Dir, err)
	}
	budget, err = startbinding.RequestedBudget(req, budget)
	if err != nil {
		return nil, td.ProvePreparedConflict(err)
	}
	if err = td.requireNotAlreadyStarted(); err != nil {
		return nil, err
	}
	project, err = td.store.retainTaskCreationContext(context.Background(), req)
	if err != nil {
		return nil, err
	}
	if err = td.requireTaskLaunchPermissionContext(context.Background()); err != nil {
		return nil, err
	}
	if err = td.validateExecutionDirectories(context.Background(), req); err != nil {
		return nil, err
	}
	if err = td.initializeRaw(); err != nil {
		return nil, err
	}
	executionBudget, err := req.ExecutionBudget()
	if err != nil {
		return nil, err
	}
	rec := startrecord.ProviderStartRecord{SchemaVersion: task.SchemaVersion, RootID: td.store.RootID, TaskID: td.TaskID, SpecSHA256: specHash, MetaSHA256: metaHash, BudgetNanos: budget, BudgetUnlimited: executionBudget.Unlimited(), CreatedAt: persisttime.Timestamp()}
	if err = startrecord.ValidateProviderStartRecord(&rec); err != nil {
		return nil, err
	}
	if err = td.commitRecord("provider.start", rec); err != nil {
		return nil, err
	}
	lease := newRunnerLease(td.runLock, td.store.maintLock, filepath.Join(td.Dir, "raw"))
	lease.state.project = project
	td.mu.Lock()
	td.runnerLease = lease
	td.mu.Unlock()
	success = true
	return newStartPermit(td.TaskID, lease, rec), nil
}

func (td *TaskDir) requireNotAlreadyStarted() error {
	for _, name := range []string{"provider.start", "provider.exit", "outcome.json"} {
		exists, err := td.store.exists(filepath.Join(td.Dir, name))
		if err != nil {
			return err
		}
		if exists {
			// As for a submission, the refusal needs a durable witness.
			if err = td.acknowledgeRecord(name); err != nil {
				return err
			}
			return task.ErrAlreadyStarted
		}
	}
	return nil
}

func (td *TaskDir) releaseStartPreparation(project *ConnectorContextLease) error {
	lockErr := errors.Join(td.runLock.Unlock(), td.store.maintLock.Unlock())
	if project != nil {
		return errors.Join(lockErr, project.Close())
	}
	return lockErr
}

func (td *TaskDir) initializeRaw() error {
	dir := filepath.Join(td.Dir, "raw")
	if err := td.store.mkdir(dir, td.store.faultInjector); err != nil {
		return err
	}
	for _, name := range []string{"stdout", "stderr"} {
		f, err := td.store.openFile(filepath.Join(dir, name), unix.O_CREAT|unix.O_RDWR)
		if err != nil {
			return err
		}
		info, err := f.Stat()
		if err != nil {
			return errors.Join(err, f.Close())
		}
		if info.Size() != 0 {
			return prooferr.JoinOutcome(fmt.Errorf("%w: unexplained pre-start raw bytes", task.ErrEvidenceFault), f.Close())
		}
		if err = errors.Join(diskbarrier.BarrierFile(f), f.Close()); err != nil {
			return err
		}
	}
	return td.store.barrierDir(dir)
}

// Saved evidence can outlive its workspace. Probe live directories only before
// issuing fresh execution authority, after checking immutable admission guards.
func (td *TaskDir) validateExecutionDirectories(ctx context.Context, record *taskspec.TaskRecord) error {
	normalized := *record
	if err := taskinput.NormalizeTaskRecord(td.store.Root, &normalized); err != nil {
		return err
	}
	if err := td.store.validateConnectorRecordContext(ctx, record); err != nil {
		return err
	}
	if !reflect.DeepEqual(*record, normalized) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
