package taskdir

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/launchset"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/launchinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimewinner"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stopbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/workerbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

const stopDirectory = "stop"

func (td *TaskDir) RecordLifetimeIntent(facts lifetimefacts.LifetimeIntentFacts) (*lifetimerecord.LifetimeIntentRecord, error) {
	return td.RecordLifetimeIntentContext(context.Background(), facts)
}

// RecordLifetimeIntentContext persists the lifetime scope plan under the
// caller's bounded persistence context.
func (td *TaskDir) RecordLifetimeIntentContext(ctx context.Context, facts lifetimefacts.LifetimeIntentFacts) (*lifetimerecord.LifetimeIntentRecord, error) {
	ctx, cancel, err := persisttime.Bound(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	if err = td.requireTaskLaunchPermissionContext(ctx); err != nil {
		return nil, err
	}

	if err = td.rejectRecoveredLifetimeLaunchContext(ctx); err != nil {
		return nil, err
	}

	request, _, spec, meta, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return nil, err
	}
	ownerDigest, err := lifetimerecord.LifetimeTaskOwnerSHA256(spec, meta)
	if err != nil {
		return nil, err
	}
	record := facts.Record(lifetimefacts.Owner{RootID: td.store.RootID, TaskID: td.TaskID, Kind: lifetimerecord.LifetimeOwnerTask, SHA256: ownerDigest}, facts.Deadline.UTC().Format(time.RFC3339Nano), persisttime.Timestamp())
	record.Deadline, record.Unlimited, err = taskbinding.Deadline(request, facts.Deadline)
	if err != nil {
		return nil, err
	}
	if err = lifetimerecord.ValidateLifetimeIntentRecord(&record); err != nil {
		return nil, err
	}
	if err = td.store.mkdirContext(ctx, filepath.Join(td.Dir, lifetimepath.Directory), td.store.faultInjector); err != nil {
		return nil, err
	}
	err = td.recordSameContext(ctx, filepath.Join(lifetimepath.Directory, lifetimepath.IntentName), record, func() (bool, error) {
		existing, readErr := td.ReadLifetimeIntentContext(ctx)
		if readErr != nil {
			return false, readErr
		}
		return lifetimewinner.Intent(*existing, record), nil
	})
	if err != nil {
		return nil, err
	}
	return td.ReadLifetimeIntentContext(ctx)
}

func (td *TaskDir) ReadLifetimeIntent() (*lifetimerecord.LifetimeIntentRecord, error) {
	return td.ReadLifetimeIntentContext(context.Background())
}

// ReadLifetimeIntentContext validates the intent against its admitted task
// while preserving the caller's context through every nested read.
func (td *TaskDir) ReadLifetimeIntentContext(ctx context.Context) (*lifetimerecord.LifetimeIntentRecord, error) {
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	var record lifetimerecord.LifetimeIntentRecord
	path := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.IntentName)
	if err := td.store.readRecordContext(ctx, path, &record); err != nil {
		return nil, err
	}
	if err := lifetimerecord.ValidateLifetimeIntentRecord(&record); err != nil {
		return nil, err
	}
	if err := td.matchLifetimeOwner(ctx, lifetimefacts.Owner{RootID: record.RootID, TaskID: record.TaskID, Kind: record.OwnerKind, SHA256: record.OwnerSHA256}, record.Unlimited); err != nil {
		return nil, lifetimefault.Validation(err)
	}
	return &record, nil
}

func (td *TaskDir) RecordLifetimeRegistration(facts lifetimefacts.LifetimeRegistrationFacts) (*lifetimerecord.LifetimeRegistrationRecord, error) {
	return td.RecordLifetimeRegistrationContext(context.Background(), facts)
}

// RecordLifetimeRegistrationContext persists the scope registration under the
// caller's bounded persistence context.
func (td *TaskDir) RecordLifetimeRegistrationContext(ctx context.Context, facts lifetimefacts.LifetimeRegistrationFacts) (*lifetimerecord.LifetimeRegistrationRecord, error) {
	ctx, cancel, err := persisttime.Bound(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	if err = td.rejectRecoveredLifetimeLaunchContext(ctx); err != nil {
		return nil, err
	}

	request, _, spec, meta, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return nil, err
	}
	ownerDigest, err := lifetimerecord.LifetimeTaskOwnerSHA256(spec, meta)
	if err != nil {
		return nil, err
	}
	record := facts.Record(lifetimefacts.Owner{RootID: td.store.RootID, TaskID: td.TaskID, Kind: lifetimerecord.LifetimeOwnerTask, SHA256: ownerDigest}, facts.Deadline.UTC().Format(time.RFC3339Nano), persisttime.Timestamp())
	record.Deadline, record.Unlimited, err = taskbinding.Deadline(request, facts.Deadline)
	if err != nil {
		return nil, err
	}
	record.CustodyPlacement = facts.CustodyPlacement.Clone()
	if err = lifetimerecord.ValidateLifetimeRegistrationRecord(&record); err != nil {
		return nil, err
	}
	if existing, readErr := td.ReadLifetimeRegistrationContext(ctx); readErr == nil {
		if !lifetimewinner.Registration(*existing, record) {
			return nil, taskfault.ErrIdentityMismatch
		}
		if acknowledgeErr := td.acknowledgeSameContext(ctx, filepath.Join(lifetimepath.Directory, lifetimepath.RegistrationName), true); acknowledgeErr != nil {
			return nil, acknowledgeErr
		}
		return td.ReadLifetimeRegistrationContext(ctx)
	} else if !task.RecordAbsent(readErr) {
		return nil, readErr
	}
	intent, err := td.ReadLifetimeIntentContext(ctx)
	if err != nil {
		return nil, err
	}
	if !lifetimerecord.LifetimeIntentMatchesRegistration(intent, &record) {
		return nil, taskfault.ErrIdentityMismatch
	}
	err = td.recordSameContext(ctx, filepath.Join(lifetimepath.Directory, lifetimepath.RegistrationName), record, func() (bool, error) {
		existing, readErr := td.ReadLifetimeRegistrationContext(ctx)
		if readErr != nil {
			return false, readErr
		}
		return lifetimewinner.Registration(*existing, record), nil
	})
	if err != nil {
		return nil, err
	}
	return td.ReadLifetimeRegistrationContext(ctx)
}

func (td *TaskDir) ReadLifetimeRegistration() (*lifetimerecord.LifetimeRegistrationRecord, error) {
	return td.ReadLifetimeRegistrationContext(context.Background())
}

// ReadLifetimeRegistrationContext reads the registration while preserving the
// caller's cancellation and deadline at each persistence boundary.
func (td *TaskDir) ReadLifetimeRegistrationContext(ctx context.Context) (*lifetimerecord.LifetimeRegistrationRecord, error) {
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	var record lifetimerecord.LifetimeRegistrationRecord
	path := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.RegistrationName)
	if err := td.store.readRecordContext(ctx, path, &record); err != nil {
		return nil, err
	}
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	if err := lifetimerecord.ValidateLifetimeRegistrationRecord(&record); err != nil {
		return nil, err
	}
	if err := td.matchLifetimeOwner(ctx, lifetimefacts.Owner{RootID: record.RootID, TaskID: record.TaskID, Kind: record.OwnerKind, SHA256: record.OwnerSHA256}, record.Unlimited); err != nil {
		return nil, lifetimefault.Validation(err)
	}
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	return &record, nil
}

func (td *TaskDir) LifetimeRegistrationDigest() (string, error) {
	return td.LifetimeRegistrationDigestContext(context.Background())
}

// LifetimeRegistrationDigestContext returns the persisted registration digest
// while preserving the caller's cancellation and deadline.
func (td *TaskDir) LifetimeRegistrationDigestContext(ctx context.Context) (string, error) {
	if _, err := td.ReadLifetimeRegistrationContext(ctx); err != nil {
		return "", err
	}
	data, err := td.store.readBytesContext(ctx, filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.RegistrationName), controlrecord.MaxControlRecordSize)
	if err != nil {
		return "", lifetimefault.Validation(err)
	}
	if err := persisttime.Err(ctx); err != nil {
		return "", err
	}
	return taskdigest.ComputeSHA256(data), nil
}

func (td *TaskDir) RecordLifetimeLaunch(facts lifetimefacts.LifetimeLaunchFacts) (*lifetimerecord.LifetimeLaunchRecord, error) {
	return td.RecordLifetimeLaunchContext(context.Background(), facts)
}

// RecordLifetimeLaunchContext persists one native launch while retaining the
// guardian's bounded work context for every nested read and write.
func (td *TaskDir) RecordLifetimeLaunchContext(ctx context.Context, facts lifetimefacts.LifetimeLaunchFacts) (*lifetimerecord.LifetimeLaunchRecord, error) {
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	if err := launchset.ValidateLifetimeLaunchSequence(facts.Sequence); err != nil {
		return nil, err
	}
	if _, err := td.ReadLifetimeTerminationContext(ctx); err == nil {
		// The refusal is permanent, so the termination it rests on is proven.
		if err = td.acknowledgeRecord(filepath.Join(lifetimepath.Directory, lifetimepath.TerminationName)); err != nil {
			return nil, err
		}
		return nil, task.ErrTerminalTask
	} else if !task.RecordAbsent(err) {
		return nil, err
	}
	registrationDigest, err := td.LifetimeRegistrationDigestContext(ctx)
	if err != nil {
		return nil, err
	}
	record := facts.Record(lifetimefacts.Registration{RootID: td.store.RootID, TaskID: td.TaskID, SHA256: registrationDigest}, persisttime.Timestamp())
	if err = lifetimerecord.ValidateLifetimeLaunchRecord(&record); err != nil {
		return nil, err
	}
	if err = td.requireLifetimeLaunchCapacity(ctx, &record); err != nil {
		return nil, err
	}
	name := launchinventory.TaskName(facts.Sequence)
	err = td.recordSameContext(ctx, filepath.Join(lifetimepath.Directory, name), record, func() (bool, error) {
		existing, readErr := td.readLifetimeLaunchContext(ctx, facts.Sequence)
		if readErr != nil {
			return false, readErr
		}
		return lifetimewinner.ReplayedLaunch(*existing, record), nil
	})
	if err != nil {
		return nil, err
	}
	return td.readLifetimeLaunchContext(ctx, facts.Sequence)
}

func (td *TaskDir) ReadLifetimeLaunches() ([]lifetimerecord.LifetimeLaunchRecord, error) {
	return td.ReadLifetimeLaunchesContext(context.Background())
}

// ReadLifetimeLaunchesContext reads the complete contiguous launch set while
// retaining the caller's cancellation and deadline for each record read.
func (td *TaskDir) ReadLifetimeLaunchesContext(ctx context.Context) ([]lifetimerecord.LifetimeLaunchRecord, error) {
	set, err := td.readLifetimeLaunchSetContext(ctx)
	if err != nil {
		return nil, err
	}
	return set.Records(), nil
}

// readLifetimeLaunchSetContext reads the complete contiguous launch set and
// the capacity its persisted winners already use.
func (td *TaskDir) readLifetimeLaunchSetContext(ctx context.Context) (launchinventory.Set, error) {
	if err := persisttime.Err(ctx); err != nil {
		return launchinventory.Set{}, err
	}
	sequences, refusal, err := td.store.readLifetimeLaunchInventory(ctx, filepath.Join(td.Dir, lifetimepath.Directory), launchinventory.Task())
	if err = errors.Join(refusal, err); err != nil {
		return launchinventory.Set{}, err
	}
	if err = launchinventory.RequireContiguous(sequences); err != nil {
		return launchinventory.Set{}, err
	}
	set := launchinventory.NewSet(len(sequences))
	if len(sequences) == 0 {
		return set, nil
	}
	registrationDigest, err := td.LifetimeRegistrationDigestContext(ctx)
	if err != nil {
		return launchinventory.Set{}, lifetimefault.Validation(err)
	}
	for _, sequence := range sequences {
		launch, readErr := td.readRegisteredLifetimeLaunchContext(ctx, sequence, registrationDigest)
		if readErr != nil {
			return launchinventory.Set{}, launchinventory.Missing(launchinventory.TaskName(sequence), readErr)
		}
		if err = set.Add(launch); err != nil {
			return launchinventory.Set{}, err
		}
	}
	return set, nil
}

// requireLifetimeLaunchCapacity adds a new candidate once to the capacity of
// the current complete set before it is published. A rerecord of an existing
// sequence is already counted by that set.
func (td *TaskDir) requireLifetimeLaunchCapacity(ctx context.Context, candidate *lifetimerecord.LifetimeLaunchRecord) error {
	set, err := td.readLifetimeLaunchSetContext(ctx)
	if err != nil {
		return err
	}
	return set.ReserveTask(candidate)
}

func (td *TaskDir) RecordLifetimeTermination(cause string) (*lifetimerecord.LifetimeTerminationRecord, error) {
	return td.RecordLifetimeTerminationContext(context.Background(), cause)
}

// RecordLifetimeTerminationContext persists the caller's independently proven
// empty-scope observation within its bounded persistence context. Once staging
// starts, the durable writer retains ownership through barriers and cleanup.
func (td *TaskDir) RecordLifetimeTerminationContext(ctx context.Context, cause string) (*lifetimerecord.LifetimeTerminationRecord, error) {
	ctx, cancel, err := persisttime.Bound(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	registrationDigest, err := td.LifetimeRegistrationDigestContext(ctx)
	if err != nil {
		return nil, err
	}
	launches, err := td.ReadLifetimeLaunchesContext(ctx)
	if err != nil {
		return nil, err
	}
	launchSetDigest, err := launchset.LifetimeLaunchSetDigest(launches)
	if err != nil {
		return nil, err
	}
	record := lifetimefacts.Termination(lifetimefacts.Registration{RootID: td.store.RootID, TaskID: td.TaskID, SHA256: registrationDigest}, uint64(len(launches)), launchSetDigest, cause, persisttime.Timestamp())
	if err = lifetimerecord.ValidateLifetimeTerminationRecord(&record); err != nil {
		return nil, err
	}
	err = td.recordSameContext(ctx, filepath.Join(lifetimepath.Directory, lifetimepath.TerminationName), record, func() (bool, error) {
		existing, readErr := td.ReadLifetimeTerminationContext(ctx)
		if readErr != nil {
			return false, readErr
		}
		return lifetimewinner.Termination(*existing, record), nil
	})
	if err != nil {
		return nil, err
	}
	return td.ReadLifetimeTerminationContext(ctx)
}

func (td *TaskDir) ReadLifetimeTermination() (*lifetimerecord.LifetimeTerminationRecord, error) {
	return td.ReadLifetimeTerminationContext(context.Background())
}

// ReadLifetimeTerminationContext validates termination against the complete
// launch set while preserving the caller's context for nested reads.
func (td *TaskDir) ReadLifetimeTerminationContext(ctx context.Context) (*lifetimerecord.LifetimeTerminationRecord, error) {
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	var record lifetimerecord.LifetimeTerminationRecord
	path := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.TerminationName)
	if err := td.store.readRecordContext(ctx, path, &record); err != nil {
		return nil, err
	}
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	if err := lifetimerecord.ValidateLifetimeTerminationRecord(&record); err != nil {
		return nil, err
	}
	if err := (taskbinding.Identity{RootID: td.store.RootID, TaskID: td.TaskID}).Match(record.RootID, record.TaskID); err != nil {
		return nil, err
	}
	registrationDigest, err := td.LifetimeRegistrationDigestContext(ctx)
	if err != nil {
		return nil, lifetimefault.Validation(err)
	}
	if registrationDigest != record.RegistrationSHA256 {
		return nil, taskfault.ErrIdentityMismatch
	}
	launches, err := td.ReadLifetimeLaunchesContext(ctx)
	if err != nil {
		return nil, lifetimefault.Validation(err)
	}
	digest, err := launchset.LifetimeLaunchSetDigest(launches)
	if err != nil {
		return nil, err
	}
	if uint64(len(launches)) != record.LaunchCount || digest != record.LaunchSetSHA256 {
		return nil, taskfault.ErrIdentityMismatch
	}
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	return &record, nil
}

func (td *TaskDir) HasTerminatedLifetime(cause string) (bool, error) {
	return td.HasTerminatedLifetimeContext(context.Background(), cause)
}

// HasTerminatedLifetimeContext checks the existing empty-scope proof without
// detaching its validation from the caller's context.
func (td *TaskDir) HasTerminatedLifetimeContext(ctx context.Context, cause string) (bool, error) {
	record, err := td.ReadLifetimeTerminationContext(ctx)
	return lifetimeread.Terminated(record, err, cause)
}

// StopTerminationReady is the canonical bridge between queue stopping and
// process-lifetime authority. Tasks with a registered native scope may publish
// an ended stop observation only after that exact scope has an empty proof.
// Tasks without a registration retain the queue-only path used before native
// launch and by historical records.
func (td *TaskDir) StopTerminationReady() (bool, error) {
	return td.StopTerminationReadyContext(context.Background())
}

// StopTerminationReadyContext applies the same stop-termination policy using
// the caller's context for every registration, intent, termination, and Wait read.
func (td *TaskDir) StopTerminationReadyContext(ctx context.Context) (bool, error) {
	evidence, err := lifetimeread.LoadEvidence(ctx, td)
	if err != nil {
		return false, err
	}
	if stopbinding.QueueOnly(evidence) {
		return true, nil
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	return closure.Closed(), err
}

// proveStopTerminationReadyContext applies the same policy for the owner
// that records a stop observation on it: a closure it accepts is proven
// durable, and an open lifetime costs no barrier.
func (td *TaskDir) proveStopTerminationReadyContext(ctx context.Context) (bool, error) {
	_, err := td.LoadDurableLifetimeEvidenceContext(ctx, func(evidence lifetimeclosure.LifetimeEvidence) error {
		if stopbinding.QueueOnly(evidence) {
			return nil
		}
		return lifetimeread.AcceptClosed(evidence)
	})
	if lifetimeread.NotClosedOnly(err) {
		return false, nil
	}
	return err == nil, err
}

func (td *TaskDir) readLifetimeLaunchContext(ctx context.Context, sequence uint64) (*lifetimerecord.LifetimeLaunchRecord, error) {
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	registrationDigest, err := td.LifetimeRegistrationDigestContext(ctx)
	if err != nil {
		return nil, lifetimefault.Validation(err)
	}
	return td.readRegisteredLifetimeLaunchContext(ctx, sequence, registrationDigest)
}

// readRegisteredLifetimeLaunchContext reads one launch bound to an already
// read registration digest, so a set read reads its registration once.
func (td *TaskDir) readRegisteredLifetimeLaunchContext(ctx context.Context, sequence uint64, registrationDigest string) (*lifetimerecord.LifetimeLaunchRecord, error) {
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	var record lifetimerecord.LifetimeLaunchRecord
	path := filepath.Join(td.Dir, lifetimepath.Directory, launchinventory.TaskName(sequence))
	if err := td.store.readRecordContext(ctx, path, &record); err != nil {
		return nil, err
	}
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	if err := lifetimerecord.ValidateLifetimeLaunchRecord(&record); err != nil {
		return nil, err
	}
	if record.Sequence != sequence {
		return nil, taskfault.ErrIdentityMismatch
	}
	if err := (taskbinding.Identity{RootID: td.store.RootID, TaskID: td.TaskID}).Match(record.RootID, record.TaskID); err != nil {
		return nil, err
	}
	if registrationDigest != record.RegistrationSHA256 {
		return nil, taskfault.ErrIdentityMismatch
	}
	return &record, nil
}

// refuseLifetimeDependencyTx returns the failure of a dependency a
// transaction met after a positive read. A verdict decided from it is
// released through the transaction only once the records read are proven;
// a failed proof or an interruption passes through unchanged.
func refuseLifetimeDependencyTx(tx *ControlTransaction, err error, verdict func(error) error) error {
	if errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return tx.Refuse(verdict(err))
}

func (td *TaskDir) matchLifetimeOwner(ctx context.Context, owner lifetimefacts.Owner, unlimited bool) error {
	request, _, expectedSpec, expectedMeta, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return err
	}
	return taskbinding.Identity{RootID: td.store.RootID, TaskID: td.TaskID}.MatchOwner(request, expectedSpec, expectedMeta, owner, unlimited)
}

// LifetimeWorkerDigest returns the digest of the canonical persisted worker
// winner using taskdir's persisted-byte identity semantics.
func (td *TaskDir) LifetimeWorkerDigest() (string, error) {
	return td.LifetimeWorkerDigestContext(context.Background())
}

// LifetimeWorkerDigestContext validates and hashes the persisted worker winner
// using the caller's context for both reads.
func (td *TaskDir) LifetimeWorkerDigestContext(ctx context.Context) (string, error) {
	if _, err := td.ReadLifetimeWorkerContext(ctx); err != nil {
		return "", err
	}
	data, err := td.store.readBytesContext(ctx, filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerName), controlrecord.MaxControlRecordSize)
	if err != nil {
		return "", lifetimefault.Validation(err)
	}
	return taskdigest.ComputeSHA256(data), nil
}

func (td *TaskDir) RecordLifetimeWorker(facts lifetimefacts.LifetimeWorkerFacts) (*lifetimerecord.LifetimeWorkerRecord, error) {
	return td.RecordLifetimeWorkerContext(context.Background(), facts)
}

// RecordLifetimeWorkerContext persists the managed worker identity under the
// caller's bounded persistence context.
func (td *TaskDir) RecordLifetimeWorkerContext(ctx context.Context, facts lifetimefacts.LifetimeWorkerFacts) (*lifetimerecord.LifetimeWorkerRecord, error) {
	ctx, cancel, err := persisttime.Bound(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	if err = td.rejectRecoveredLifetimeLaunchContext(ctx); err != nil {
		return nil, err
	}

	registration, err := td.ReadLifetimeRegistrationContext(ctx)
	if err != nil {
		return nil, err
	}
	registrationDigest, err := td.LifetimeRegistrationDigestContext(ctx)
	if err != nil {
		return nil, err
	}
	record := facts.Record(lifetimefacts.Registration{RootID: td.store.RootID, TaskID: td.TaskID, SHA256: registrationDigest}, persisttime.Timestamp())
	if err = lifetimerecord.ValidateLifetimeWorkerRecord(&record); err != nil {
		return nil, err
	}
	if record.BootID != registration.BootID {
		return nil, taskfault.ErrIdentityMismatch
	}
	err = td.recordSameContext(ctx, filepath.Join(lifetimepath.Directory, lifetimepath.WorkerName), record, func() (bool, error) {
		existing, readErr := td.ReadLifetimeWorkerContext(ctx)
		if readErr != nil {
			return false, readErr
		}
		return lifetimewinner.Worker(*existing, record), nil
	})
	if err != nil {
		return nil, err
	}
	return td.ReadLifetimeWorkerContext(ctx)
}

func (td *TaskDir) ReadLifetimeWorker() (*lifetimerecord.LifetimeWorkerRecord, error) {
	return td.ReadLifetimeWorkerContext(context.Background())
}

// ReadLifetimeWorkerContext validates the worker and its registration binding
// without detaching any nested read from the caller's context.
func (td *TaskDir) ReadLifetimeWorkerContext(ctx context.Context) (*lifetimerecord.LifetimeWorkerRecord, error) {
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	var record lifetimerecord.LifetimeWorkerRecord
	path := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerName)
	if err := td.store.readRecordContext(ctx, path, &record); err != nil {
		return nil, err
	}
	if err := lifetimerecord.ValidateLifetimeWorkerRecord(&record); err != nil {
		return nil, err
	}
	registration, err := td.ReadLifetimeRegistrationContext(ctx)
	if err != nil {
		return nil, lifetimefault.Validation(err)
	}
	registrationDigest, err := td.LifetimeRegistrationDigestContext(ctx)
	if err != nil {
		return nil, lifetimefault.Validation(err)
	}
	if record.RootID != td.store.RootID || record.TaskID != td.TaskID || record.RegistrationSHA256 != registrationDigest || record.BootID != registration.BootID {
		return nil, taskfault.ErrIdentityMismatch
	}
	return &record, nil
}

// RecordLifetimeWorkerWait persists the create-once managed-worker completion
// disposition. An empty WorkerSHA256 is accepted when no worker started or
// when a started worker has no persisted identity to bind to; the closure
// policy in package task decides which scopes may close on such a Wait.
func (td *TaskDir) RecordLifetimeWorkerWait(facts lifetimefacts.LifetimeWorkerWaitFacts) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	return td.RecordLifetimeWorkerWaitContext(context.Background(), facts)
}

// RecordLifetimeWorkerWaitContext persists the managed-worker completion
// disposition under the caller's bounded persistence context.
func (td *TaskDir) RecordLifetimeWorkerWaitContext(ctx context.Context, facts lifetimefacts.LifetimeWorkerWaitFacts) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	ctx, cancel, err := persisttime.Bound(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()

	binding, err := td.lifetimeWorkerWaitBindingContext(ctx)
	if err != nil {
		return nil, err
	}
	observedAt := facts.ObservedAt
	if observedAt.IsZero() {
		observedAt = time.Now().UTC()
	}
	record := facts.Record(lifetimefacts.Registration{RootID: td.store.RootID, TaskID: td.TaskID, SHA256: binding.RegistrationDigest}, observedAt.UTC().Format(time.RFC3339Nano))
	if err = binding.Match(&record); err != nil {
		return nil, err
	}
	return td.recordLifetimeWorkerWaitCandidateContext(ctx, record)
}

func (td *TaskDir) recordLifetimeWorkerWaitCandidateContext(ctx context.Context, record lifetimerecord.LifetimeWorkerWaitRecord) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	// A differing valid winner is a store conflict, not an identity failure:
	// the comparison is kept apart so that the winner is proven like a match,
	// and a failed proof stays a retryable uncertainty without the conflict.
	var conflict *lifetimerecord.LifetimeWorkerWaitRecord
	err := td.recordSameContext(ctx, filepath.Join(lifetimepath.Directory, lifetimepath.WorkerWaitName), record, func() (bool, error) {
		existing, readErr := td.ReadLifetimeWorkerWaitContext(ctx)
		if readErr != nil {
			return false, readErr
		}
		conflict = nil
		if !lifetimewinner.WorkerWait(*existing, record) {
			conflict = existing
		}
		return true, nil
	})
	// A collision can fail its cleanup barrier before readSame sees the
	// winner. Only a new attempt can decide a conflict after that failure.
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		return nil, err
	}
	if conflict != nil {
		// The guardian stops retrying on a conflict, so it is returned only
		// after this explicit proof of the winner completes. A failed proof
		// or a context ended before it returns no winner and stays retryable;
		// the attempt's other causes, such as stage cleanup, stay reported.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, errors.Join(err, ctxErr)
		}
		winner, conflictErr := td.conflictingLifetimeWinner(conflict, filepath.Join(lifetimepath.Directory, lifetimepath.WorkerWaitName))
		return winner, prooferr.JoinOutcome(conflictErr, err)
	}
	if err != nil {
		winner, readErr := td.ReadLifetimeWorkerWaitContext(ctx)
		if readErr != nil {
			return nil, errors.Join(err, readErr)
		}
		if !lifetimewinner.WorkerWait(*winner, record) {
			// The losing attempt's own causes, such as its stage cleanup,
			// stay reported beside the conflict.
			conflict, conflictErr := td.conflictingLifetimeWinner(winner, filepath.Join(lifetimepath.Directory, lifetimepath.WorkerWaitName))
			return conflict, prooferr.JoinOutcome(conflictErr, err)
		}
		return winner, err
	}
	return td.ReadLifetimeWorkerWaitContext(ctx)
}

// conflictingLifetimeWinner reports a validated create-once winner that
// differs from the caller's candidate. The winner is returned only after its
// directory barrier succeeds, so a caller may rely on it as durable; a failed
// barrier remains retryable and returns no winner.
func (td *TaskDir) conflictingLifetimeWinner(winner *lifetimerecord.LifetimeWorkerWaitRecord, name string) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	if err := td.acknowledgeRecord(name); err != nil {
		return nil, err
	}
	return winner, errors.Join(task.ErrLifetimeRecordConflict, task.ErrInvariantFault)
}

// ReadLifetimeWorkerWait returns the strictly validated child Wait winner.
func (td *TaskDir) ReadLifetimeWorkerWait() (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	return td.ReadLifetimeWorkerWaitContext(context.Background())
}

// ReadLifetimeWorkerWaitContext validates the child Wait winner and all of its
// registration and worker evidence within the caller's context.
func (td *TaskDir) ReadLifetimeWorkerWaitContext(ctx context.Context) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	var record lifetimerecord.LifetimeWorkerWaitRecord
	path := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerWaitName)
	if err := td.store.readRecordContext(ctx, path, &record); err != nil {
		return nil, err
	}
	if err := lifetimerecord.ValidateLifetimeWorkerWaitRecord(&record); err != nil {
		return nil, err
	}
	if record.Result == lifetimerecord.LifetimeWorkerWaitAbsent {
		evidence, err := lifetimeread.LoadDependencies(ctx, td)
		if err != nil {
			return nil, lifetimefault.Completion(err)
		}
		if err = lifetimeclosure.ValidateLifetimeCompletionBinding(&record, evidence); err != nil {
			return nil, err
		}
		return &record, nil
	}
	binding, err := td.lifetimeWorkerWaitBindingContext(ctx)
	if err != nil {
		return nil, lifetimefault.Validation(err)
	}
	if err := binding.Match(&record); err != nil {
		return nil, err
	}
	return &record, nil
}

func (td *TaskDir) lifetimeWorkerWaitBindingContext(ctx context.Context) (workerbinding.Evidence, error) {
	var binding workerbinding.Evidence
	var err error
	if binding.Registration, err = td.ReadLifetimeRegistrationContext(ctx); err != nil {
		return workerbinding.Evidence{}, err
	}
	if binding.RegistrationDigest, err = td.LifetimeRegistrationDigestContext(ctx); err != nil {
		return workerbinding.Evidence{}, err
	}
	worker, workerErr := td.ReadLifetimeWorkerContext(ctx)
	if task.RecordAbsent(workerErr) {
		launches, launchErr := td.ReadLifetimeLaunchesContext(ctx)
		if launchErr != nil && !task.RecordAbsent(launchErr) {
			return workerbinding.Evidence{}, launchErr
		}
		binding.Launches = launches
		return binding, nil
	}
	if workerErr != nil {
		return workerbinding.Evidence{}, workerErr
	}
	binding.Worker = worker
	if binding.WorkerDigest, err = td.LifetimeWorkerDigestContext(ctx); err != nil {
		return workerbinding.Evidence{}, err
	}
	return binding, nil
}

// RecordLifetimeWorkerAbsenceContext is called only by the lifetime transition
// owner after a positive native absence witness. The original completion
// destination remains create-once, including an ambiguous publication retry.
func (td *TaskDir) RecordLifetimeWorkerAbsenceContext(ctx context.Context, proof lifetimerecord.LifetimeAbsenceProof, observedBootID string) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	ctx, cancel, err := persisttime.Bound(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	evidence, err := lifetimeread.LoadDependencies(ctx, td)
	if err != nil {
		return nil, err
	}
	candidate, err := lifetimeclosure.NewLifetimeWorkerAbsence(evidence, proof, observedBootID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	return td.recordLifetimeWorkerWaitCandidateContext(ctx, candidate)
}

func (td *TaskDir) rejectRecoveredLifetimeLaunchContext(ctx context.Context) error {
	completion, err := td.ReadLifetimeWorkerWaitContext(ctx)
	if task.RecordAbsent(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if lifetimerecord.LifetimeWorkerWaitProvesAbsence(completion) {
		// The refusal is permanent, so the Wait it rests on and the lifetime
		// records that Wait is bound to are proven first.
		if err = td.acknowledgeRecord(filepath.Join(lifetimepath.Directory, lifetimepath.WorkerWaitName)); err != nil {
			return err
		}
		return task.ErrTerminalTask
	}
	return nil
}
