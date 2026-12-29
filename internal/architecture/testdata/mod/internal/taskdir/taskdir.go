// Package taskdir is the fixture's record store.
package taskdir

import (
	"context"
	"fmt"

	"example.test/fixture/internal/taskdir/taskfacts"

	"example.test/fixture/internal/task/recordfault"

	"example.test/fixture/internal/task/prooferr"

	"example.test/fixture/internal/task"
)

// ControlReading selects proving or observing reads.
type ControlReading int

const (
	ProveControlReads ControlReading = iota
	ObserveControlReads
)

// ControlTransaction is one locked control transaction.
type ControlTransaction struct{ failed bool }

// ControlDir is one control directory.
type ControlDir struct{ dir string }

func (tx *ControlTransaction) prove() error {
	if tx.failed {
		return fmt.Errorf("%w: barrier failed", prooferr.ErrUncertainDurability)
	}
	return nil
}

// Prove proves the records read so far.
func (tx *ControlTransaction) Prove() error { return tx.prove() }

// Refuse returns verdict once the records read so far are proven.
func (tx *ControlTransaction) Refuse(verdict error) error {
	if err := tx.prove(); err != nil {
		return err
	}
	return verdict
}

// Read decodes one record.
func (tx *ControlTransaction) Read(name string, record any) error {
	if name == "" || record == nil {
		return fmt.Errorf("read %s", name)
	}
	return nil
}

// Put writes one record.
func (tx *ControlTransaction) Put(name string, record any) (bool, error) {
	if err := tx.prove(); err != nil {
		return false, err
	}
	return name != "" && record != nil, nil
}

// Independent marks err as decided independently of the records read.
func (tx *ControlTransaction) Independent(err error) error {
	if err == nil || tx == nil {
		return err
	}
	return err
}

// IndependentNative marks err independent when every leaf cause is a
// native fault.
func (tx *ControlTransaction) IndependentNative(err error) error {
	return tx.Independent(err)
}

// classifyNativeFault marks a native cleanup fault, then classifies it.
func (tx *ControlTransaction) classifyNativeFault(cleanup error) error {
	return prooferr.Classify(task.ErrEvidenceFault, tx.IndependentNative(cleanup))
}

// nativeVerdict marks a class through the native mark.
func (tx *ControlTransaction) nativeVerdict() error {
	return tx.IndependentNative(fmt.Errorf("root: %w", recordfault.ErrIdentityMismatch)) // want "proof/independent-mark marks recordfault.ErrIdentityMismatch independent of the records read; mark the fault, then classify it"
}

// rawCleanup marks a store fault raw outside IndependentNative, so a
// finding of the same primitive would survive a failed proof.
func (tx *ControlTransaction) rawCleanup(cleanup error) error {
	return tx.Independent(cleanup) // want "proof/independent-mark taskdir.ControlTransaction).Independent referenced outside its owners: a fault survives a failed proof only where its owner marks it independent of the records read"
}

// aliasedClassify classifies a fault inside its mark through a local alias
// of prooferr.Classify.
func (tx *ControlTransaction) aliasedClassify(cleanup error) error {
	label := prooferr.Classify
	return tx.IndependentNative(label(task.ErrEvidenceFault, cleanup)) // want "proof/independent-mark marks task.ErrEvidenceFault independent of the records read; mark the fault, then classify it"
}

// aliasedClassifyOutside classifies through the alias outside the mark.
func (tx *ControlTransaction) aliasedClassifyOutside(cleanup error) error {
	label := prooferr.Classify
	return label(task.ErrEvidenceFault, tx.IndependentNative(cleanup))
}

// starWrapped hides the class behind a * width inside the mark.
func (tx *ControlTransaction) starWrapped() error {
	return tx.IndependentNative(fmt.Errorf("%*w", 1, task.ErrEvidenceFault)) // want "proof/independent-mark marks task.ErrEvidenceFault independent of the records read; mark the fault, then classify it"
}

// RemoveCacheRecord deletes one cache record that matches expected.
func (tx *ControlTransaction) RemoveCacheRecord(family string, sequence uint64, expected any) error {
	if family == "" || sequence == 0 || expected == nil {
		return fmt.Errorf("remove %s", family)
	}
	return tx.prove()
}

func (tx *ControlTransaction) ReplaceSchedulerRetention(_ any) error {
	return tx.prove()
}

func (tx *ControlTransaction) ReplaceAlertSetting(_ any) error {
	return tx.prove()
}

// WithLock runs fn and proves what it read.
func (d *ControlDir) WithLock(_ context.Context, fn func(*ControlTransaction) error) error {
	tx := &ControlTransaction{}
	err := fn(tx)
	if proveErr := tx.prove(); proveErr != nil {
		return fmt.Errorf("%w: %w", err, proveErr)
	}
	return err
}

// TryWithLock is WithLock without waiting.
func (d *ControlDir) TryWithLock(ctx context.Context, fn func(*ControlTransaction) error) error {
	return d.WithLock(ctx, fn)
}

// TryObserve reads without proving.
func (d *ControlDir) TryObserve(_ context.Context, fn func(*ControlTransaction) error) error {
	return fn(&ControlTransaction{})
}

// TryRead reads with the given mode without waiting.
func (d *ControlDir) TryRead(ctx context.Context, reading ControlReading, fn func(*ControlTransaction) error) error {
	return d.ReadWithLock(ctx, reading, fn)
}

// ReadWithLock reads with the given mode.
func (d *ControlDir) ReadWithLock(ctx context.Context, reading ControlReading, fn func(*ControlTransaction) error) error {
	if reading == ObserveControlReads {
		return fn(&ControlTransaction{})
	}
	return d.WithLock(ctx, fn)
}

// ControlValue returns read's value only after the transaction run by run
// proved.
func ControlValue[T any](run func(func(*ControlTransaction) error) error, read func(*ControlTransaction) (T, error)) (T, error) {
	var zero T
	var value T
	err := run(func(tx *ControlTransaction) error {
		var readErr error
		value, readErr = read(tx)
		return readErr
	})
	if err != nil {
		return zero, err
	}
	return value, nil
}

// Durable is a proven value.
type Durable[T any] struct{ Value T }

// DurableForTest builds a proven value for a fake store.
func DurableForTest[T any](value T) Durable[T] { return Durable[T]{Value: value} }

// TaskDir is one task directory.
type TaskDir struct{ ID string }

// SubmissionPermit authorizes one submission.
type SubmissionPermit struct{ ID string }

// PrepareSubmission eagerly publishes the submission marker.
func (td *TaskDir) PrepareSubmission() (*SubmissionPermit, error) {
	return td.PrepareSubmissionContext(context.Background())
}

// PrepareSubmissionContext eagerly publishes the submission marker.
func (td *TaskDir) PrepareSubmissionContext(context.Context) (*SubmissionPermit, error) {
	return &SubmissionPermit{ID: td.ID}, nil
}

// SubmissionReservation is a reserved, unpublished submission.
type SubmissionReservation struct{ ID string }

// PublishAndConsumeContext publishes the submission marker.
func (r *SubmissionReservation) PublishAndConsumeContext(context.Context) error {
	return nil
}

// withRecheckLockContext waits for the run lock.
func (td *TaskDir) withRecheckLockContext(_ context.Context, fn func() error) error {
	return fn()
}

// withRecheckLock waits for the run lock after a rejected outcome.
func (td *TaskDir) withRecheckLock(fn func() error) error {
	return td.withRecheckLockContext(context.Background(), fn)
}

// RecheckAvailableContext decorates a rejected outcome.
func (td *TaskDir) RecheckAvailableContext(ctx context.Context) error {
	return td.withRecheckLockContext(ctx, func() error {
		if err := td.loadRecheckSourceContext(ctx, ObserveControlReads); err != nil {
			return err
		}
		return td.readCachedRecheckContext(ctx, 0) // want "authority/report-only report-only function reads in a caller-selected mode through taskdir.TaskDir).readCachedRecheckContext"
	})
}

// CollectReportContext is a registered report-only observer that waits for
// the run lock.
func (td *TaskDir) CollectReportContext(ctx context.Context) error {
	return td.withRecheckLockContext(ctx, func() error { return nil }) // want "authority/run-lock-wait taskdir.TaskDir).withRecheckLockContext referenced outside its owners: a waiting run-lock acquisition may collide with the runner's single nonblocking start (docs/architecture.md, passive observation)"
}

// retirementFactsOwnedContext is a registered mixed-mode function: the
// observing branch reads passively, the other proves.
// An observing callback keeps its ordinary report result.
func (td *TaskDir) retirementFactsOwnedContext(ctx context.Context, dir *ControlDir, reading ControlReading) (bool, error) {
	if reading == ObserveControlReads {
		var retired bool
		err := dir.TryObserve(ctx, func(tx *ControlTransaction) error {
			retired = true
			for _, retired = range []bool{true} {
			}
			p := &retired
			return tx.Read("retired.json", p)
		})
		return retired, err
	}
	return ControlValue(func(fn func(*ControlTransaction) error) error { return dir.WithLock(ctx, fn) }, func(*ControlTransaction) (bool, error) {
		return true, nil
	})
}

// RetirementFacts selects the mode.
func (td *TaskDir) RetirementFacts(ctx context.Context, dir *ControlDir, reading ControlReading) (bool, error) {
	return td.retirementFactsOwnedContext(ctx, dir, reading)
}

// ProvePreparedRecords is the acting counterpart of PreparedRecords.
func (td *TaskDir) ProvePreparedRecords() (string, string, error) {
	return td.ID, td.ID, nil
}

func (tx *ControlTransaction) convertedMark() error {
	return tx.IndependentNative(error(task.ErrEvidenceFault)) // want "proof/independent-mark marks task.ErrEvidenceFault independent of the records read; mark the fault, then classify it"
}

func (tx *ControlTransaction) convertedFault(err error) error {
	return prooferr.Classify(task.ErrEvidenceFault, tx.IndependentNative(error(err)))
}

func (tx *ControlTransaction) markedOutcome(err error) error {
	return tx.IndependentNative(prooferr.JoinOutcome(task.ErrEvidenceFault, err)) // want "proof/independent-mark marks task.ErrEvidenceFault independent of the records read; mark the fault, then classify it"
}

func (tx *ControlTransaction) markedCause(err error) error {
	return prooferr.JoinOutcome(task.ErrEvidenceFault, tx.IndependentNative(err))
}

func (tx *ControlTransaction) markedObservation() error {
	return tx.IndependentNative(prooferr.RecordObservation(task.ErrEvidenceFault)) // want "proof/independent-mark marks task.ErrEvidenceFault independent of the records read; mark the fault, then classify it"
}

type Store struct{}

func (*Store) ReadTaskExecutionClosureContext(context.Context, string) error { return nil }

func (*Store) ProveTaskExecutionClosureContext(context.Context, string) error { return nil }

func (*Store) ProveTaskExecutionClosureWithoutMemoContext(context.Context, string) error { return nil }

type ReadOnlyStore struct{}

func (*ReadOnlyStore) ReadDurableNamespaceRefusalContext(context.Context, string) (bool, error) {
	return false, nil
}

func (*ReadOnlyStore) ReadConnectorExecutionClosureContext(context.Context, string) error {
	return nil
}

func (*Store) visibleRecordRefusal(_ string, err error) error { return err }

func (td *TaskDir) ProvePreparedRead(err error) error {
	return (&Store{}).visibleRecordRefusal(td.ID, err)
}

func (td *TaskDir) readWinnerContext(_ context.Context, mode ControlReading) error {
	if mode != ObserveControlReads {
		return (&Store{}).visibleRecordRefusal(td.ID, task.ErrEvidenceFault)
	}
	return nil
}

func (td *TaskDir) loadRecheckSourceContext(ctx context.Context, reading ControlReading) error {
	return td.readWinnerContext(ctx, reading)
}

func (td *TaskDir) readCachedRecheckContext(_ context.Context, mode ControlReading) error {
	return td.publicationRefusal(mode, task.ErrEvidenceFault)
}

func (td *TaskDir) sessionProofWitnessContext(ctx context.Context, reading ControlReading) error {
	return td.readWinnerContext(ctx, reading)
}

// A zero or caller-selected mode can issue a proof.
func (td *TaskDir) inspectWinnerContext(ctx context.Context, reading ControlReading) error {
	read := td.readWinnerContext
	return read(ctx, reading)
}

func (td *TaskDir) retirementPublicationOwnedContext(ctx context.Context) error {
	read := td.readWinnerContext
	return read(ctx, 0) // want "authority/report-only report-only function reads in a caller-selected mode through taskdir.TaskDir).readWinnerContext"
}

func (td *TaskDir) retirementReleaseContext(ctx context.Context, mode ControlReading) error {
	return td.sessionProofWitnessContext(ctx, mode) // want "authority/report-only report-only function reads in a caller-selected mode through taskdir.TaskDir).sessionProofWitnessContext"
}

func (td *TaskDir) sessionProofAcquisitionError(ctx context.Context, mode ControlReading, err error) error {
	if err != nil {
		return (&Store{}).visibleRecordRefusal(td.ID, err) // want "authority/report-only report-only function uses writer taskdir.Store).visibleRecordRefusal"
	}
	if err = td.loadRecheckSourceContext(ctx, mode); err != nil { // want "authority/report-only report-only function reads in a caller-selected mode through taskdir.TaskDir).loadRecheckSourceContext"
		return td.ProvePreparedRead(err) // want "authority/report-only report-only function uses writer taskdir.TaskDir).ProvePreparedRead"
	}
	return td.terminalProofOwnedContext(ctx) // want "authority/report-only report-only function uses writer taskdir.TaskDir).terminalProofOwnedContext"
}

func (td *TaskDir) terminalProofOwnedContext(ctx context.Context) error {
	return td.sessionProofWitnessContext(ctx, ProveControlReads)
}

// The lock holder can prove its own witness. Even in this one caller,
// the lock failure diagnostic cannot be combined with a different writer.
func (td *TaskDir) terminalProofContext(ctx context.Context, mode ControlReading, lockErr error) error {
	if lockErr != nil {
		diagnostic := td.sessionProofAcquisitionError(ctx, mode, lockErr) // want "authority/acting-reader acting function uses report-only taskdir.TaskDir).sessionProofAcquisitionError; it uses writer taskdir.TaskDir).ProvePreparedRead"
		return td.ProvePreparedRead(diagnostic)
	}
	return td.terminalProofOwnedContext(ctx)
}

// Proof of one reading does not authorize an action on a separate report.
func (td *TaskDir) actOnRecheckOffer(ctx context.Context) error {
	if err := td.RecheckAvailableContext(ctx); err != nil { // want "authority/acting-reader acting function uses report-only taskdir.TaskDir).RecheckAvailableContext; it uses writer taskdir.TaskDir).ProvePreparedRead"
		return err
	}
	return td.ProvePreparedRead(nil)
}

func (td *TaskDir) Inspect() (*taskfacts.TaskInspection, error) {
	return td.InspectContext(context.Background())
}

func (td *TaskDir) InspectContext(ctx context.Context) (*taskfacts.TaskInspection, error) {
	// A registered reader may forward the explicit passive mode through a bound method.
	read := td.inspectContext
	return read(ctx, ObserveControlReads)
}

func (td *TaskDir) ReportContext(ctx context.Context) (*taskfacts.TaskInspection, error) {
	return td.inspectContext(ctx, ObserveControlReads)
}

func (td *TaskDir) inspectContext(ctx context.Context, reading ControlReading) (*taskfacts.TaskInspection, error) {
	if err := td.inspectWinnerContext(ctx, reading); err != nil {
		return nil, err
	}
	return taskfacts.Published(), nil
}

func (td *TaskDir) inspectForAction(ctx context.Context, publicationOnly bool) (*taskfacts.TaskInspection, error) {
	view, err := td.inspectContext(ctx, ProveControlReads)
	if err != nil || !publicationOnly || view.HasPublication() {
		if err = td.ProvePreparedRead(err); err != nil {
			return nil, err
		}
	}
	return view, nil
}

func (td *TaskDir) InspectPublicationContext(ctx context.Context) (*taskfacts.TaskInspection, error) {
	return td.inspectForAction(ctx, true)
}

func (td *TaskDir) InspectDurableContext(ctx context.Context) (*taskfacts.TaskInspection, error) {
	return td.inspectForAction(ctx, false)
}

func (td *TaskDir) LogDescriptorsContext(ctx context.Context) (*taskfacts.TaskInspection, error) {
	return td.InspectContext(ctx)
}

func (td *TaskDir) OutcomeReferenceContext(ctx context.Context, prove bool) (*taskfacts.TaskInspection, error) {
	if prove {
		return td.InspectPublicationContext(ctx) // want "authority/report-only report-only function uses writer taskdir.TaskDir).InspectPublicationContext"
	}
	return td.InspectContext(ctx)
}

func (td *TaskDir) submissionResult(ctx context.Context) (*taskfacts.TaskInspection, error) {
	return td.InspectContext(ctx) // want "authority/inspection-reader taskdir.TaskDir).InspectContext referenced outside its owners: raw inspection grants no authority. Use an acting inspection outside named reports"
}

func unregisteredInspection() func(*TaskDir, context.Context) (*taskfacts.TaskInspection, error) {
	return (*TaskDir).InspectContext // want "authority/inspection-reader taskdir.TaskDir).InspectContext referenced outside its owners: raw inspection grants no authority. Use an acting inspection outside named reports"
}

func (td *TaskDir) cancellationResult() (*taskfacts.TaskInspection, error) {
	read := td.Inspect // want "authority/inspection-reader taskdir.TaskDir).Inspect referenced outside its owners: the context-free raw inspection is fixture-only"
	return read()
}

func unregisteredReport(ctx context.Context, td *TaskDir) (*taskfacts.TaskInspection, error) {
	return td.ReportContext(ctx) // want "authority/inspection-reader taskdir.TaskDir).ReportContext referenced outside its owners: a state report does not read the output. Use another inspection to act on a task or serve its bytes"
}

func correctedResult(ctx context.Context, td *TaskDir) (*taskfacts.TaskInspection, error) {
	return td.InspectPublicationContext(ctx)
}

func (td *TaskDir) publicationRefusal(mode ControlReading, err error) error {
	if mode == ObserveControlReads {
		return err
	}
	return (&Store{}).visibleRecordRefusal(td.ID, err)
}

func (td *TaskDir) readSealForDecision(_ context.Context, mode ControlReading) error {
	return td.publicationRefusal(mode, task.ErrEvidenceFault)
}

func (td *TaskDir) readSealContext(ctx context.Context, mode ControlReading) error {
	if err := td.readSealForDecision(ctx, mode); err != nil { // want "authority/report-only report-only function reads in a caller-selected mode through taskdir.TaskDir).readSealForDecision"
		return td.publicationRefusal(mode, err) // want "authority/report-only report-only function reads in a caller-selected mode through taskdir.TaskDir).publicationRefusal"
	}
	return td.readSealForDecision(ctx, ObserveControlReads)
}

func (td *TaskDir) proveDispositionSubject() error { return td.ProvePreparedRead(nil) }

func (td *TaskDir) requireOperatorDispositionEligibleContext(mode ControlReading) error {
	if mode == ProveControlReads {
		return td.proveDispositionSubject()
	}
	return nil
}

func (td *TaskDir) confirmExistingDisposition() error { return td.proveDispositionSubject() }

func (td *TaskDir) PrepareOperatorDispositionContext(ctx context.Context, mode ControlReading) error {
	if _, err := td.InspectContext(ctx); err != nil {
		return err
	}
	if _, err := td.inspectContext(ctx, mode); err != nil { // want "authority/report-only report-only function reads in a caller-selected mode through taskdir.TaskDir).inspectContext"
		return err
	}
	if err := td.inspectWinnerContext(ctx, mode); err != nil { // want "authority/report-only report-only function reads in a caller-selected mode through taskdir.TaskDir).inspectWinnerContext"
		return err
	}
	if err := td.requireOperatorDispositionEligibleContext(ObserveControlReads); err != nil {
		return err
	}
	if err := td.requireOperatorDispositionEligibleContext(mode); err != nil { // want "authority/report-only report-only function reads in a caller-selected mode through taskdir.TaskDir).requireOperatorDispositionEligibleContext"
		return err
	}
	if err := td.confirmExistingDisposition(); err != nil { // want "authority/report-only report-only function uses writer taskdir.TaskDir).confirmExistingDisposition"
		return err
	}
	return td.proveDispositionSubject() // want "authority/report-only report-only function uses writer taskdir.TaskDir).proveDispositionSubject"
}

func (d *ControlDir) Put(name string, record any) (bool, error) {
	return name != "" && record != nil, nil
}

func (d *ControlDir) PutContext(_ context.Context, name string, record any) (bool, error) {
	return name != "" && record != nil, nil
}
