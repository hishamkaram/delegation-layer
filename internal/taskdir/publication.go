package taskdir

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/outcomebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/payloadfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stageoutcome"

	"golang.org/x/sys/unix"
)

func (td *TaskDir) withCollectionCheckContext(ctx context.Context, check func() error, lock func(context.Context) error, fn func() (*taskoutcome.OutcomeRecord, error, error)) (out *taskoutcome.OutcomeRecord, cleanupErr, resultErr error) {
	if err := td.store.maintLock.LockSHNonblockingContext(ctx); err != nil {
		return nil, nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.store.maintLock.Unlock()) }()
	if check != nil {
		if err := check(); err != nil {
			return nil, nil, err
		}
	}
	if err := lock(ctx); err != nil {
		return nil, nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.runLock.Unlock()) }()
	return fn()
}

// lockForCollection takes the run lock exclusively only when there is something
// to publish. Observers read an exclusive hold as a living runner, so a
// collector that finds no seal shares the lock with them. A runner's own hold
// refuses both. Once the lock is shared, no runner is left to add a seal.
func (td *TaskDir) lockForCollection(ctx context.Context) error {
	finished, err := td.sealedOrPublished()
	if err != nil {
		return err
	}
	if !finished {
		if err = td.runLock.LockSHNonblockingContext(ctx); err != nil {
			return err
		}
		if finished, err = td.sealedOrPublished(); err == nil && !finished {
			return nil
		}
		if err = errors.Join(err, td.runLock.Unlock()); err != nil {
			return err
		}
	}
	return td.runLock.LockEXNonblockingContext(ctx)
}

func (td *TaskDir) sealedOrPublished() (bool, error) {
	for _, name := range []string{"provider.exit", "outcome.json"} {
		exists, err := td.store.entryExists(filepath.Join(td.Dir, name))
		if err != nil || exists {
			return exists, err
		}
	}
	return false, nil
}

func (td *TaskDir) withCollection(fn func() (*taskoutcome.OutcomeRecord, error, error)) (*taskoutcome.OutcomeRecord, error, error) {
	return td.withCollectionCheckContext(context.Background(), nil, td.runLock.LockEXNonblockingContext, fn)
}

var errNoOutcome = errors.New("outcome absent")

func (td *TaskDir) readWinner(meta *taskmeta.MetaRecord, specHash, metaHash string) (*taskoutcome.OutcomeRecord, error) {
	return td.readWinnerContext(context.Background(), meta, specHash, metaHash, ProveControlReads)
}

// publicationRefusal settles a record-based refusal before a reader can
// act on it. Callers prove successful reads with the other records they use.
func (td *TaskDir) publicationRefusal(reading ControlReading, err error) error {
	if reading == ObserveControlReads {
		return err
	}
	return td.store.visibleRecordRefusal(td.Dir, err)
}

func (td *TaskDir) readWinnerContext(ctx context.Context, meta *taskmeta.MetaRecord, specHash, metaHash string, onRefusal ControlReading) (*taskoutcome.OutcomeRecord, error) {
	out, err := td.readWinnerRecordContext(ctx, meta, specHash, metaHash)
	return td.classifyWinner(out, err, onRefusal)
}

// reportWinnerContext is readWinnerContext for a report of current state. It
// accepts the recorded output sizes instead of reading the output again.
func (td *TaskDir) reportWinnerContext(ctx context.Context, meta *taskmeta.MetaRecord, specHash, metaHash string) (*taskoutcome.OutcomeRecord, error) {
	out, err := td.readOutcomeRecordContext(ctx, meta, specHash, metaHash)
	if err == nil && !td.outcomeSizesMatch(ctx, out, meta, specHash, metaHash) {
		err = td.verifyOutcomeOutputContext(ctx, out)
	}
	return td.classifyWinner(out, err, ObserveControlReads)
}

func (td *TaskDir) classifyWinner(out *taskoutcome.OutcomeRecord, err error, onRefusal ControlReading) (*taskoutcome.OutcomeRecord, error) {
	// A no-follow refusal of outcome.json precedes any winner read. Only a
	// refused dependency of a read winner has an evidence fault below.
	refusedOpen := errors.Is(err, unix.ELOOP) && !prooferr.DecisionIs(err, task.ErrEvidenceFault)
	if err == nil {
		return out, nil
	}
	if errors.Is(err, errNoOutcome) {
		return nil, err
	}
	if !prooferr.ContextInterruptionOnly(err) && !recordfault.IOFailed(err) && !refusedOpen {
		err = prooferr.Classify(task.ErrInvariantFault, err)
	}
	return nil, td.publicationRefusal(onRefusal, err)
}

func (td *TaskDir) readWinnerRecordContext(ctx context.Context, meta *taskmeta.MetaRecord, specHash, metaHash string) (*taskoutcome.OutcomeRecord, error) {
	outcome, err := td.readOutcomeRecordContext(ctx, meta, specHash, metaHash)
	if err != nil {
		return nil, err
	}
	if err = td.verifyOutcomeOutputContext(ctx, outcome); err != nil {
		return nil, err
	}
	return outcome, nil
}

// readOutcomeRecordContext validates the outcome record alone. The output it
// names is not checked.
func (td *TaskDir) readOutcomeRecordContext(ctx context.Context, meta *taskmeta.MetaRecord, specHash, metaHash string) (*taskoutcome.OutcomeRecord, error) {
	var outcome taskoutcome.OutcomeRecord
	if err := td.store.readRecordContext(ctx, filepath.Join(td.Dir, "outcome.json"), &outcome); err != nil {
		// Only an authoritative uninterrupted absence means no outcome. A
		// missing file joined with cancellation or a closed reader is not.
		if task.RecordAbsent(err) {
			return nil, errNoOutcome
		}
		return nil, err
	}
	if err := outcomebinding.Validate(&outcome, td.store.RootID, td.TaskID, meta, specHash, metaHash); err != nil {
		return nil, recordfault.Content(err)
	}
	return &outcome, nil
}

// verifyOutcomeOutputContext reads the payload and all captured output, and
// compares their digests with the outcome.
func (td *TaskDir) verifyOutcomeOutputContext(ctx context.Context, outcome *taskoutcome.OutcomeRecord) error {
	digest, size, err := td.store.fileDigestContext(ctx, filepath.Join(td.Dir, outcome.Payload.Basename))
	if err != nil {
		return payloadfault.Dependency(err)
	}
	if digest != outcome.Payload.SHA256 || size != outcome.Payload.Length {
		return task.ErrEvidenceFault
	}
	_, evidence, err := td.rawManifestContext(ctx)
	if err != nil {
		return payloadfault.Dependency(err)
	}
	if outcome.EvidenceSHA256 != evidence {
		return task.ErrEvidenceFault
	}
	return nil
}

// acknowledgeWinner returns the winner only once its directory barrier
// succeeds; a failed barrier returns no winner beside the uncertainty.
func (td *TaskDir) acknowledgeWinner(outcome *taskoutcome.OutcomeRecord) (*taskoutcome.OutcomeRecord, error) {
	if err := td.acknowledgeRecord("outcome.json"); err != nil {
		return nil, err
	}
	return outcome, nil
}

// Collect only publishes the registered pure predicate's decision after validating
// the complete immutable evidence set. It can never acquire Start authority.
func (td *TaskDir) Collect(predicate predicateref.PredicateRef) (*taskoutcome.OutcomeRecord, error, error) {
	return td.CollectContext(context.Background(), predicate)
}

func (td *TaskDir) CollectContext(ctx context.Context, predicate predicateref.PredicateRef) (*taskoutcome.OutcomeRecord, error, error) {
	return td.collectContext(ctx, predicate, ProveControlReads)
}

// CollectReportContext is CollectContext for a caller that only reports the
// outcome, such as the collect command. It publishes a sealed outcome exactly
// as CollectContext does, with that publication's own barrier. An outcome
// already published is returned as read: no proof is issued, so the report
// cannot fail on one and its result grants nothing.
func (td *TaskDir) CollectReportContext(ctx context.Context, predicate predicateref.PredicateRef) (*taskoutcome.OutcomeRecord, error, error) {
	return td.collectContext(ctx, predicate, ObserveControlReads)
}

func (td *TaskDir) collectContext(ctx context.Context, predicate predicateref.PredicateRef, reading ControlReading) (*taskoutcome.OutcomeRecord, error, error) {
	if err := persisttime.Err(ctx); err != nil {
		return nil, nil, err
	}

	return td.withCollectionCheckContext(ctx, func() error {
		_, meta, _, _, err := td.loadAndValidatePreparedSetContext(ctx)
		if err != nil {
			return err
		}
		if !predicate.Equal(meta.Predicate) {
			return task.ErrIncompatiblePredicate
		}
		for _, name := range []string{"outcome.json", "provider.exit", "provider.start"} {
			exists, err := td.store.entryExists(filepath.Join(td.Dir, name))
			if err != nil {
				return err
			}
			if exists {
				return nil
			}
		}
		return task.ErrNoSeal
	}, td.lockForCollection, func() (*taskoutcome.OutcomeRecord, error, error) {
		return td.collectOwnedContext(ctx, predicate, reading)
	})
}

// Finalize retains the consumed runner's maintenance/run lease through pure
// publication. It never reacquires or exposes a way to bypass collection locks.
func (td *TaskDir) Finalize(predicate predicateref.PredicateRef) (*taskoutcome.OutcomeRecord, error, error) {
	state, err := td.ownedRunner()
	if err != nil {
		return nil, nil, err
	}
	defer state.mu.Unlock()
	if !state.sealed || state.activeWriters != 0 || state.poisoned != nil {
		return nil, nil, task.ErrEvidenceFault
	}
	return td.collectOwned(predicate)
}

func (td *TaskDir) collectOwned(predicate predicateref.PredicateRef) (*taskoutcome.OutcomeRecord, error, error) {
	return td.collectOwnedContext(context.Background(), predicate, ProveControlReads)
}

func (td *TaskDir) collectOwnedContext(ctx context.Context, predicate predicateref.PredicateRef, reading ControlReading) (*taskoutcome.OutcomeRecord, error, error) {
	_, meta, spec, metaHash, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return nil, nil, err
	}
	if !predicate.Equal(meta.Predicate) {
		return nil, nil, task.ErrIncompatiblePredicate
	}
	winner, err := td.readWinnerContext(ctx, meta, spec, metaHash, reading)
	if err == nil {
		if reading == ObserveControlReads {
			return winner, nil, nil
		}
		winner, err = td.acknowledgeWinner(winner)
		return winner, nil, err
	}
	if !errors.Is(err, errNoOutcome) {
		return nil, nil, err
	}
	// Missing payload beneath an existing outcome is a fault, not permission to
	// publish another verdict.
	exists, err := td.store.exists(filepath.Join(td.Dir, "outcome.json"))
	if err != nil {
		return nil, nil, err
	}
	if exists {
		return nil, nil, task.ErrEvidenceFault
	}
	seal, err := td.readSealForDecision(ctx, predicate, spec, metaHash, reading)
	if prooferr.DecisionIs(err, task.ErrNoSeal) {
		return nil, nil, task.ErrNoSeal
	}
	if err != nil {
		return nil, nil, err
	}
	// A seal left visible by a failed publication barrier is proven before
	// any payload or outcome is derived from it, so a derived record never
	// outlives the seal it rests on.
	if err = td.acknowledgeRecord("provider.exit"); err != nil {
		return nil, nil, err
	}
	interpreter, err := td.store.predicates.Resolve(predicate)
	if err != nil {
		return nil, nil, err
	}
	return td.evaluateAndPublishContext(ctx, interpreter, seal, spec, metaHash)
}

func (td *TaskDir) publishCandidate(candidate *taskoutcome.OutcomeRecord, reader io.Reader) (*taskoutcome.OutcomeRecord, error, error) {
	return td.publishCandidateContext(context.Background(), candidate, reader)
}

func (td *TaskDir) publishCandidateContext(ctx context.Context, candidate *taskoutcome.OutcomeRecord, reader io.Reader) (*taskoutcome.OutcomeRecord, error, error) {
	if err := taskoutcome.ValidateOutcomeRecord(candidate); err != nil {
		return nil, nil, err
	}
	data, err := recordcodec.MarshalControl(candidate)
	if err != nil {
		return nil, nil, err
	}
	if err = td.ensurePayloadContext(ctx, candidate.Payload, reader); err != nil {
		return nil, nil, err
	}
	return td.commitOutcomeContext(context.WithoutCancel(ctx), candidate, data)
}

func (td *TaskDir) commitOutcomeContext(ctx context.Context, candidate *taskoutcome.OutcomeRecord, data []byte) (*taskoutcome.OutcomeRecord, error, error) {
	committed, cleanupErr, err := td.store.stageReaderContext(ctx, td.Dir, "outcome.json", bytes.NewReader(data), td.store.faultInjector)
	if stageoutcome.Winner(err, cleanupErr) {
		// The losing stage's own cleanup result stays visible on every
		// classification of the existing winner.
		_, meta, spec, metaHash, readErr := td.loadAndValidatePreparedSetContext(ctx)
		if readErr != nil {
			return nil, cleanupErr, readErr
		}
		winner, readErr := td.readWinnerContext(ctx, meta, spec, metaHash, ProveControlReads)
		if readErr != nil {
			return nil, cleanupErr, readErr
		}
		winner, readErr = td.acknowledgeWinner(winner)
		if readErr != nil {
			return nil, cleanupErr, readErr
		}
		if !taskoutcome.CompareOutcomes(candidate, winner) {
			return winner, cleanupErr, task.ErrOutcomeConflict
		}
		return winner, cleanupErr, nil
	}
	if err != nil {
		return nil, cleanupErr, err
	}
	if !committed {
		return nil, cleanupErr, prooferr.ErrUncertainDurability
	}
	return candidate, cleanupErr, nil
}

func (td *TaskDir) ensurePayloadContext(ctx context.Context, descriptor taskpayload.PayloadDescriptor, reader io.Reader) error {
	path := filepath.Join(td.Dir, descriptor.Basename)
	exists, err := td.store.exists(path)
	if err != nil {
		return payloadfault.Read(err)
	}
	if !exists {
		_, cleanupErr, stageErr := td.store.stageReaderContext(ctx, td.Dir, descriptor.Basename, reader, td.store.faultInjector)
		if stageErr != nil && !stageoutcome.Winner(stageErr, cleanupErr) {
			return errors.Join(stageErr, cleanupErr)
		}
		if cleanupErr != nil {
			return cleanupErr
		}
	}
	if err = td.verifyPublishedPayload(ctx, path, descriptor); err != nil {
		return err
	}
	return td.store.acknowledgeDirectory(td.Dir)
}

// Native read failures do not establish a conflict with the published bytes.
// A missing, unsafe or mismatched destination after publication does.
func (td *TaskDir) verifyPublishedPayload(ctx context.Context, path string, descriptor taskpayload.PayloadDescriptor) error {
	digest, size, err := td.store.fileDigestContext(ctx, path)
	if err != nil {
		return payloadfault.Read(err)
	}
	if digest != descriptor.SHA256 || size != descriptor.Length {
		return task.ErrInvariantFault
	}
	return nil
}

// PublishCandidateForTest is the explicit adversarial fixture seam. Normal
// collectors use Collect; callers cannot override its predicate-derived result.
func (td *TaskDir) PublishCandidateForTest(verdict, basename string, content []byte, predicate predicateref.PredicateRef) (*taskoutcome.OutcomeRecord, error, error) {
	return td.withCollection(func() (*taskoutcome.OutcomeRecord, error, error) {
		return td.candidateForTest(verdict, basename, content, predicate)
	})
}

func (td *TaskDir) candidateForTest(verdict, basename string, content []byte, predicate predicateref.PredicateRef) (*taskoutcome.OutcomeRecord, error, error) {
	_, meta, spec, metaHash, e := td.loadAndValidatePreparedSet()
	if e != nil {
		return nil, nil, e
	}
	if !predicate.Equal(meta.Predicate) {
		return nil, nil, task.ErrIncompatiblePredicate
	}
	candidate := taskoutcome.OutcomeRecord{SchemaVersion: task.SchemaVersion, RootID: td.store.RootID, TaskID: td.TaskID, SpecSHA256: spec, MetaSHA256: metaHash, Verdict: verdict, Predicate: predicate, Payload: taskpayload.PayloadDescriptor{Basename: basename, Length: int64(len(content)), SHA256: taskdigest.ComputeSHA256(content)}}
	// Validate the proposed descriptor before opening or staging any candidate.
	candidate.EvidenceSHA256 = taskdigest.ComputeSHA256(nil)
	if e = taskoutcome.ValidateOutcomeRecord(&candidate); e != nil {
		return nil, nil, e
	}
	winner, e := td.readWinner(meta, spec, metaHash)
	if e == nil {
		candidate.EvidenceSHA256 = winner.EvidenceSHA256
		winner, e = td.acknowledgeWinner(winner)
		if e != nil {
			return winner, nil, e
		}
		if !taskoutcome.CompareOutcomes(&candidate, winner) {
			return winner, nil, task.ErrOutcomeConflict
		}
		return winner, nil, nil
	}
	if !errors.Is(e, errNoOutcome) {
		return nil, nil, e
	}
	exists, e := td.store.exists(filepath.Join(td.Dir, "outcome.json"))
	if e != nil {
		return nil, nil, e
	}
	if exists {
		return nil, nil, task.ErrEvidenceFault
	}
	seal, e := td.readSeal(predicate, spec, metaHash)
	if e != nil {
		return nil, nil, e
	}
	candidate.EvidenceSHA256 = seal.ManifestSHA256
	return td.publishCandidate(&candidate, bytes.NewReader(content))
}

func (td *TaskDir) OpenPayload(outcome *taskoutcome.OutcomeRecord) (io.ReadCloser, error) {
	if err := taskoutcome.ValidateOutcomeRecord(outcome); err != nil {
		return nil, err
	}
	return td.store.openFile(filepath.Join(td.Dir, outcome.Payload.Basename), unix.O_RDONLY)
}

// PublishRecordCandidateForTest injects a complete rival descriptor solely for
// adversarial fixtures. A foreign candidate cannot authorize a new outcome.
func (td *TaskDir) PublishRecordCandidateForTest(candidate *taskoutcome.OutcomeRecord, content []byte) (*taskoutcome.OutcomeRecord, error, error) {
	return td.withCollection(func() (*taskoutcome.OutcomeRecord, error, error) {
		if err := taskoutcome.ValidateOutcomeRecord(candidate); err != nil {
			return nil, nil, err
		}
		_, meta, spec, metaHash, err := td.loadAndValidatePreparedSet()
		if err != nil {
			return nil, nil, err
		}
		winner, err := td.readWinner(meta, spec, metaHash)
		if err == nil {
			winner, err = td.acknowledgeWinner(winner)
			if err != nil {
				return winner, nil, err
			}
			if !taskoutcome.CompareOutcomes(candidate, winner) {
				return winner, nil, task.ErrOutcomeConflict
			}
			return winner, nil, nil
		}
		if !errors.Is(err, errNoOutcome) {
			return nil, nil, err
		}
		return td.validateRecordCandidate(candidate, content, meta, spec, metaHash)
	})
}

func (td *TaskDir) validateRecordCandidate(candidate *taskoutcome.OutcomeRecord, content []byte, meta *taskmeta.MetaRecord, spec, metaHash string) (*taskoutcome.OutcomeRecord, error, error) {
	if err := outcomebinding.Candidate(candidate, content, td.store.RootID, td.TaskID, meta, spec, metaHash); err != nil {
		return nil, nil, err
	}
	seal, err := td.readSeal(meta.Predicate, spec, metaHash)
	if err != nil {
		return nil, nil, err
	}
	if candidate.EvidenceSHA256 != seal.ManifestSHA256 {
		return nil, nil, taskfault.ErrIdentityMismatch
	}
	exists, err := td.store.exists(filepath.Join(td.Dir, "outcome.json"))
	if err != nil {
		return nil, nil, err
	}
	if exists {
		return nil, nil, task.ErrEvidenceFault
	}
	return td.publishCandidate(candidate, bytes.NewReader(content))
}
