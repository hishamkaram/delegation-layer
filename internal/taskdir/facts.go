package taskdir

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/disposition"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/startedrecord"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

// ReadTaskEvidence uses the existing rooted validators without opening task
// locks or granting a TaskDir handle to the consumer. Records can advance while
// reading; missing dependencies are faults, never a new absence witness. A
// task absent or vanished under a valid retirement record is ErrTaskPruned.
func (r *ReadOnlyStore) ReadTaskEvidence(ctx context.Context, id string) (taskfacts.TaskEvidence, error) {
	return r.readTaskEvidence(ctx, id, readOutput)
}

// ReportTaskEvidence is ReadTaskEvidence for a report of current state, such
// as a task list. It checks output as TaskDir.ReportContext does, and leaves
// out Logs and OutcomeSHA256, whose readers always read the output.
func (r *ReadOnlyStore) ReportTaskEvidence(ctx context.Context, id string) (taskfacts.TaskEvidence, error) {
	return r.readTaskEvidence(ctx, id, compareOutputSizes)
}

// outputCheck says how evidence checks output against its records.
type outputCheck int

const (
	readOutput outputCheck = iota
	compareOutputSizes
)

func (r *ReadOnlyStore) readTaskEvidence(ctx context.Context, id string, output outputCheck) (_ taskfacts.TaskEvidence, resultErr error) {
	if ctx == nil {
		return taskfacts.TaskEvidence{TaskID: id}, context.Canceled
	}
	defer r.classifyTaskRead(ctx, id, &resultErr)
	pin, err := r.store.PinRootContext(ctx)
	if err != nil {
		return taskfacts.TaskEvidence{TaskID: id}, err
	}
	evidence, err := r.readTaskEvidenceWithPin(ctx, id, pin, output)
	if err != nil {
		return evidence, err
	}
	after, err := r.store.PinRootContext(ctx)
	if err == nil && !after.Equal(pin) {
		err = taskfault.ErrIdentityMismatch
	}
	return evidence, err
}

func (r *ReadOnlyStore) readTaskEvidenceWithPin(ctx context.Context, id string, pin RootPin, output outputCheck) (taskfacts.TaskEvidence, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	evidence := taskfacts.TaskEvidence{TaskID: id}
	if err := r.checkReadContext(ctx); err != nil {
		return evidence, err
	}
	exists, err := r.store.TaskEntryExists(id)
	evidence.Exists = exists
	if err != nil {
		return evidence, err
	}
	if !exists {
		return evidence, r.store.requireTaskNotRetiredContext(ctx, id)
	}
	td := &TaskDir{store: r.store, TaskID: id, Dir: filepath.Join(r.store.Root, "tasks", id)}
	if err = readClosureAndPublication(ctx, td, &evidence, output); err != nil {
		return evidence, err
	}
	if err = readTaskEvidenceRecords(ctx, td, &evidence, output); err != nil {
		return evidence, err
	}
	readDisposition, closureErr := disposition.ShouldRead(evidence.Inspection, evidence.Lifetime)
	if closureErr != nil {
		return evidence, closureErr
	}
	if readDisposition {
		evidence.OperatorDisposition, err = td.readOperatorDispositionWithPinContext(ctx, pin)
		if task.RecordAbsent(err) {
			err = nil
		}
		if err != nil {
			return evidence, err
		}
	}
	evidence.Stops, err = td.ReadStopRecords()
	if err != nil || output == compareOutputSizes {
		return evidence, errors.Join(err, ctx.Err())
	}
	evidence.Logs, err = td.LogDescriptorsContext(ctx)
	return evidence, errors.Join(err, ctx.Err())
}

// readClosureAndPublication reads closure first, then publication. The lifetime
// owner records native worker Wait after the runner seals or publishes normal
// completion: an advancing writer must not pair new closure with an older
// no-seal view.
func readClosureAndPublication(ctx context.Context, td *TaskDir, evidence *taskfacts.TaskEvidence, output outputCheck) error {
	var lifetimeErr, err error
	evidence.Lifetime, lifetimeErr = lifetimeread.LoadEvidence(ctx, td)
	if output == compareOutputSizes && ctx.Err() == nil {
		// A report still names a published outcome beside a damaged lifetime.
		evidence.Inspection, err = td.ReportContext(ctx)
		return errors.Join(lifetimeErr, err)
	}
	if lifetimeErr != nil {
		return lifetimeErr
	}
	evidence.Inspection, err = td.InspectContext(ctx)
	return err
}

func readTaskEvidenceRecords(ctx context.Context, td *TaskDir, evidence *taskfacts.TaskEvidence, output outputCheck) error {
	var err error
	evidence.Submission, err = optionalTaskEvidenceRecord(ctx, td, "submit.json", td.ReadSubmission)
	if err != nil {
		return err
	}
	evidence.Receipt, err = optionalTaskEvidenceRecord(ctx, td, "supervisor.ref.json", td.ReadSupervisorReceipt)
	if err != nil {
		return err
	}
	evidence.Started, err = optionalTaskEvidenceRecord(ctx, td, "provider.started.json", td.readStartedEvidence)
	if err != nil {
		return err
	}
	if evidence.Inspection.SealExists {
		_, meta, specHash, metaHash, readErr := td.PreparedIdentity()
		if readErr != nil {
			return readErr
		}
		if output == compareOutputSizes {
			evidence.Seal, err = td.reportSealContext(ctx, meta.Predicate, specHash, metaHash)
		} else {
			evidence.Seal, err = td.readSealContext(ctx, meta.Predicate, specHash, metaHash)
		}
		if err != nil {
			return err
		}
	}
	if evidence.Inspection.Outcome != nil && output == readOutput {
		evidence.OutcomeSHA256, err = td.OutcomeReferenceContext(ctx)
	}
	return errors.Join(err, ctx.Err())
}

type taskEvidenceRecord interface {
	*tasksubmit.SubmitRecord | *supervisorreceipt.SupervisorReceipt | *startedrecord.ProviderStartedRecord
}

func optionalTaskEvidenceRecord[T taskEvidenceRecord](ctx context.Context, td *TaskDir, name string, read func() (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	present, err := td.store.entryExists(filepath.Join(td.Dir, name))
	if err != nil || !present {
		return zero, err
	}
	record, err := read()
	if prooferr.ContextInterruptionOnly(err) {
		return zero, err
	}
	if err != nil {
		return zero, prooferr.Classify(task.ErrEvidenceFault, err)
	}
	return record, ctx.Err()
}

func (td *TaskDir) readStartedEvidence() (*startedrecord.ProviderStartedRecord, error) {
	_, _, specHash, metaHash, err := td.PreparedIdentity()
	if err != nil {
		return nil, err
	}
	var started startedrecord.ProviderStartedRecord
	if err = td.store.readRecord(filepath.Join(td.Dir, "provider.started.json"), &started); err != nil {
		return nil, err
	}
	if err = startedrecord.ValidateProviderStartedRecord(&started); err != nil {
		return nil, err
	}
	if started.RootID != td.store.RootID || started.TaskID != td.TaskID || started.SpecSHA256 != specHash || started.MetaSHA256 != metaHash {
		return nil, taskfault.ErrIdentityMismatch
	}
	present, err := td.store.exists(filepath.Join(td.Dir, "provider.start"))
	if err != nil {
		return nil, err
	}
	if !present {
		return nil, task.ErrEvidenceFault
	}
	return &started, nil
}

// ProveTaskRecordsContext makes durable every record a caller has just read
// from one task: its own directory and, where they exist, its lifetime and
// stop records. A caller that persists a result derived from those records
// elsewhere calls it after the read and before that write. It proves nothing
// about a record that was absent.
func (r *ReadOnlyStore) ProveTaskRecordsContext(ctx context.Context, id string) error {
	if err := recordid.ValidateTaskID(id); err != nil {
		return err
	}
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return err
	}
	directory := filepath.Join(r.store.Root, "tasks", id)
	if err := r.store.acknowledgeDirectory(directory); err != nil {
		return err
	}
	for _, name := range []string{lifetimepath.Directory, stopDirectory} {
		present, err := r.store.entryExists(filepath.Join(directory, name))
		if err != nil {
			return err
		}
		if !present {
			continue
		}
		if err = r.store.acknowledgeDirectory(filepath.Join(directory, name)); err != nil {
			return err
		}
	}
	return ctx.Err()
}
