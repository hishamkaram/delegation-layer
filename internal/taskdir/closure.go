package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/closurememo"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/closureobservation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

type connectorClosureCandidate struct {
	*executionclosure.Selection
	raw map[string][]byte
}

func (r *ReadOnlyStore) ReadConnectorExecutionClosureContext(ctx context.Context, id string) (executionclosure.ConnectorExecutionClosureObservation, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return executionclosure.ConnectorExecutionClosureObservation{}, err
	}
	var proof *executionclosure.ConnectorExecutionClosure
	err := r.withBorrowedConnectorStoreContext(ctx, func(store *Store) error {
		var readErr error
		proof, readErr = store.readConnectorExecutionClosureContext(ctx, id, ObserveControlReads, nil)
		return readErr
	})
	return closureobservation.Observe(proof, err, CleanupFault(err))
}

// ReadTaskExecutionClosureContext observes canonical task closure with the
// same existing-inode exclusions as the read-only connector projection. It
// does not require a connector origin and never creates files or task state.
// It reports the closure the current records show and syncs none of them, so
// its result authorizes no change; a caller that acts on closure uses
// ProveTaskExecutionClosureContext.
// A cleanup error retains this exact Store until its cleanup owner releases it.
func (s *Store) ReadTaskExecutionClosureContext(ctx context.Context, id string) (executionclosure.ConnectorExecutionClosureObservation, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return executionclosure.ConnectorExecutionClosureObservation{}, err
	}
	proof, err := s.readConnectorExecutionClosureContext(ctx, id, ObserveControlReads, nil)
	return closureobservation.Observe(proof, err, CleanupFault(err))
}

// ProveTaskExecutionClosureWithoutMemoContext is
// ReadTaskExecutionClosureContext for a caller that acts on closure outside
// the task store. Its canonical proof makes the closure's files and their
// directories durable, a failed barrier is prooferr.ErrUncertainDurability with
// no proof returned, and it writes nothing.
func (s *Store) ProveTaskExecutionClosureWithoutMemoContext(ctx context.Context, id string) (executionclosure.ConnectorExecutionClosureObservation, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return executionclosure.ConnectorExecutionClosureObservation{}, err
	}
	proof, err := s.readConnectorExecutionClosureContext(ctx, id, ProveControlReads, nil)
	return closureobservation.Observe(proof, err, CleanupFault(err))
}

// ProveTaskExecutionClosureContext is ReadTaskExecutionClosureContext for a
// mutating maintenance owner. Its canonical proof makes the closure's files
// and their directories durable, and a failed barrier is
// prooferr.ErrUncertainDurability with no proof returned. After a canonical proof
// of a monotonic lifetime closure it also records the derived closure memo,
// so later observations of the same unchanged evidence do not repeat the
// canonical validation. The memo is never closure authority; passive
// observers must use the read method.
func (s *Store) ProveTaskExecutionClosureContext(ctx context.Context, id string) (executionclosure.ConnectorExecutionClosureObservation, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return executionclosure.ConnectorExecutionClosureObservation{}, err
	}
	var memoRecordFailure error
	proof, err := s.readConnectorExecutionClosureContext(ctx, id, ProveControlReads, &memoRecordFailure)
	observation, err := closureobservation.Observe(proof, err, CleanupFault(err))
	if observation.Proof != nil {
		observation.MemoRecordFailure = memoRecordFailure
	}
	return observation, err
}

// readConnectorExecutionClosureContext decides closure canonically, or from an
// unchanged closure memo. A recorded memo is validated only under the same
// task exclusions as the canonical decision; when memoRecordFailure is set, a
// canonical proof of a monotonic lifetime closure also records a new memo.
// reading says whether the canonical decision makes its evidence durable.
func (s *Store) readConnectorExecutionClosureContext(ctx context.Context, id string, reading ControlReading, memoRecordFailure *error) (proof *executionclosure.ConnectorExecutionClosure, resultErr error) {
	if err := s.maintLock.LockSHNonblockingContext(ctx); err != nil {
		return nil, closureobservation.Classify(err, executionclosure.ConnectorClosureMissingOwner, CleanupFault(err))
	}
	defer s.finishConnectorMaintenance(&resultErr)
	td, err := s.newTaskHandle(id, false)
	if err != nil {
		return nil, closureobservation.Classify(err, executionclosure.ConnectorClosureMissingOwner, CleanupFault(err))
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	// A memo exists only for a monotonic closure, whose canonical preflight
	// always proceeds to the exclusions. Without one the flow is unchanged.
	memoed, err := s.exists(td.closureMemoPath())
	if err != nil {
		return nil, err
	}
	if !memoed {
		candidate, preflightErr := td.readConnectorClosureCandidateContext(ctx)
		if preflightErr != nil || candidate == nil {
			return nil, preflightErr
		}
	}
	resultErr = td.withConnectorTaskExclusionContext(ctx, false, func() error {
		var readErr error
		proof, readErr = td.connectorClosureOwnedContext(ctx, reading, memoRecordFailure)
		return readErr
	})
	return proof, resultErr
}

// connectorClosureOwnedContext runs under the task exclusions. An unchanged
// memo reproduces its proof; otherwise the canonical decision does, proving
// its evidence durable unless reading only observes. A nil memoRecordFailure
// records nothing; otherwise a new closure is recorded and a dropped memo
// write failure is stored there.
func (td *TaskDir) connectorClosureOwnedContext(ctx context.Context, reading ControlReading, memoRecordFailure *error) (proof *executionclosure.ConnectorExecutionClosure, resultErr error) {
	directories, err := td.openClosureMemoDirectories()
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, directories.close()) }()
	memo, err := td.readClosureMemo(directories)
	if err != nil {
		return nil, err
	}
	if memo != nil {
		matched, matchErr := td.closureMemoMatches(ctx, directories, memo)
		if matchErr != nil {
			return nil, matchErr
		}
		if matched {
			return &executionclosure.ConnectorExecutionClosure{Kind: memo.Kind, ReferenceSHA256: memo.ReferenceSHA256}, nil
		}
	}
	candidate, err := td.verifyConnectorClosureOwnedCandidateContext(ctx, reading)
	if err != nil || candidate == nil {
		return nil, err
	}
	proof = &executionclosure.ConnectorExecutionClosure{Kind: candidate.Kind, ReferenceSHA256: taskdigest.ComputeSHA256(candidate.raw[candidate.Reference])}
	// An existing memo that no longer matches is left untouched: the evidence
	// gained valid records after it was written, and the canonical proof above
	// already decided this observation.
	if memoRecordFailure == nil || memo != nil || !closurememo.Eligible(candidate.Kind) {
		return proof, nil
	}
	created, err := td.newClosureMemo(ctx, directories, candidate)
	if err != nil {
		// Evidence that changed under the task exclusions is a fault, not a
		// cache miss.
		return nil, err
	}
	if created == nil {
		return proof, nil
	}
	cleanupErr, writeErr := td.recordClosureMemo(ctx, created)
	if cleanupErr != nil {
		// A retained stage file stays visible as a fault.
		return nil, errors.Join(cleanupErr, writeErr)
	}
	if err = ctx.Err(); err != nil {
		// The ended observation stays a pure interruption; a concurrent write
		// failure only lost acceleration and must not turn it into a fault.
		return nil, err
	}
	// Any other write failure only loses acceleration and leaves no stage: the
	// canonical proof above already decided this observation. An unpublished
	// memo is absent and the next maintenance owner records again; a linked
	// memo whose directory barrier failed holds the proven bytes, and if a
	// crash loses it, it is absent again. Recording must never turn a proven
	// closure into a fault; the failure goes to the caller to report.
	*memoRecordFailure = writeErr
	return proof, nil
}

// verifyConnectorClosureOwnedCandidateContext is the canonical owned decision.
// It returns the candidate whose named records it read twice with equal
// bytes; that check holds for every reading. A proving reading also makes
// those files and their directories durable between the two reads; an
// observing one syncs nothing and so can fail on no barrier.
func (td *TaskDir) verifyConnectorClosureOwnedCandidateContext(ctx context.Context, reading ControlReading) (*connectorClosureCandidate, error) {
	candidate, err := td.readConnectorClosureCandidateContext(ctx)
	if err != nil || candidate == nil {
		return nil, err
	}
	if reading == ProveControlReads {
		if err = td.verifyConnectorClosureFilesContext(ctx, candidate.Names); err != nil {
			return nil, err
		}
	}
	verified, err := td.readConnectorClosureCandidateContext(ctx)
	if err != nil {
		return nil, err
	}
	if verified == nil || verified.Kind != candidate.Kind || verified.Reference != candidate.Reference || !reflect.DeepEqual(verified.raw, candidate.raw) {
		return nil, task.ErrEvidenceFault
	}
	return verified, nil
}

func (td *TaskDir) readConnectorClosureCandidateContext(ctx context.Context) (candidate *connectorClosureCandidate, resultErr error) {
	prepared := false
	resultErr = td.withPreparedSetSnapshot(ctx, func() error {
		prepared = true
		var readErr error
		candidate, readErr = td.readConnectorClosureCandidatePreparedContext(ctx)
		return readErr
	})
	if !prepared {
		return nil, closureobservation.Classify(resultErr, executionclosure.ConnectorClosurePartialEvidence, resultErr != nil && CleanupFault(resultErr))
	}
	return candidate, resultErr
}

// readConnectorClosureCandidatePreparedContext reads one candidate after its
// caller validated the prepared set for the whole read.
func (td *TaskDir) readConnectorClosureCandidatePreparedContext(ctx context.Context) (*connectorClosureCandidate, error) {
	evidence, err := lifetimeread.LoadEvidence(ctx, td)
	if err != nil {
		return nil, err
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil {
		return nil, err
	}
	var selection *executionclosure.Selection
	if closure.Closed() {
		selection, err = executionclosure.Native(closure, evidence)
	} else {
		selection, err = td.unlaunchedConnectorClosureCandidateContext(ctx)
	}
	if err != nil || selection == nil {
		return nil, err
	}
	candidate := &connectorClosureCandidate{Selection: selection, raw: map[string][]byte{}}
	for _, name := range candidate.Names {
		data, readErr := td.store.readBytesContext(ctx, filepath.Join(td.Dir, name), controlrecord.MaxControlRecordSize)
		if prooferr.ContextInterruptionOnly(readErr) {
			return nil, readErr
		}
		if readErr != nil {
			return nil, prooferr.Classify(task.ErrEvidenceFault, readErr)
		}
		candidate.raw[name] = data
	}
	return candidate, nil
}

func (td *TaskDir) unlaunchedConnectorClosureCandidateContext(ctx context.Context) (*executionclosure.Selection, error) {
	eligible, err := td.unlaunchedTaskEvidenceContext(ctx)
	if err != nil || !eligible {
		return nil, err
	}
	// The candidate only names the refusal; the closure proof barriers every
	// file it names before any caller acts on it.
	name, digest, err := td.findPermanentLaunchRefusalContext(ctx)
	if err != nil {
		return nil, err
	}
	if digest == "" || name == "outcome.json" {
		return nil, nil
	}
	absent, err := td.taskRecordsAbsentContext(ctx, "result.txt", "publish.reject")
	if err != nil || !absent {
		return nil, err
	}
	return &executionclosure.Selection{Kind: executionclosure.ConnectorClosureNeverStarted, Reference: name, Names: []string{name}}, nil
}

// verifyConnectorClosureFilesContext barriers every named closure file and
// every directory that names it.
func (td *TaskDir) verifyConnectorClosureFilesContext(ctx context.Context, names []string) error {
	parents := map[string]bool{td.Dir: true, filepath.Dir(td.Dir): true, td.store.Root: true}
	for _, name := range names {
		path := filepath.Join(td.Dir, name)
		file, err := td.store.openFile(path, os.O_RDONLY)
		if err != nil {
			return err
		}
		err = td.store.barrierConnectorEvidence(ctx, path, func() error { return diskbarrier.BarrierFile(file) })
		if err = errors.Join(err, file.Close()); err != nil {
			return err
		}
		parents[filepath.Dir(path)] = true
	}
	for directory := range parents {
		if err := td.store.barrierConnectorEvidence(ctx, directory, func() error { return td.store.barrierDir(directory) }); err != nil {
			return err
		}
	}
	return ctx.Err()
}
