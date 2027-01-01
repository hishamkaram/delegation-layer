package taskdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/lockcontention"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/sessionclaim"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/strayfile"
)

// sessionClaimSuffix follows the claimant's task ID in a claim file name.
const sessionClaimSuffix = ".claim.json"

func (td *TaskDir) sessionDirectory(provider, conversation string) string {
	return filepath.Join(td.store.Root, "sessions", taskdigest.ComputeSHA256([]byte(provider+":"+conversation)))
}

func (td *TaskDir) withSession(provider, conversation string, fn func(string) error) (resultErr error) {
	return td.withSessionContext(context.Background(), provider, conversation, fn)
}

func (td *TaskDir) withSessionContext(ctx context.Context, provider, conversation string, fn func(string) error) (resultErr error) {
	if err := persisttime.Err(ctx); err != nil {
		return err
	}
	if err := td.store.maintLock.LockSHNonblockingContext(ctx); err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, td.store.maintLock.Unlock()) }()
	dir := td.sessionDirectory(provider, conversation)
	if err := td.store.mkdirContext(ctx, dir, td.store.faultInjector); err != nil {
		return err
	}
	lock, err := td.openSessionLock(dir)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, lock.Close()) }()
	// This lock protects short metadata mutations, not the active provider turn.
	// A runner and collector may release the same claim concurrently. Serialize
	// those mutations; the claim records still reject a genuinely active owner.
	acquisition, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err = lock.LockEX(acquisition); err != nil {
		return prooferr.Classify(task.ErrSessionBusy, err)
	}
	return fn(dir)
}

func (td *TaskDir) readClaim(dir, id, provider, conversation string) (*sessionclaim.SessionClaimRecord, error) {
	var claim sessionclaim.SessionClaimRecord
	if err := td.store.readRecord(filepath.Join(dir, id+sessionClaimSuffix), &claim); err != nil {
		return nil, err
	}
	if err := sessionclaim.ValidateSessionClaimRecord(&claim); err != nil {
		return nil, recordfault.Content(err)
	}
	if claim.TaskID != id || claim.RootID != td.store.RootID || claim.Provider != provider || claim.ConversationID != conversation {
		return nil, taskfault.ErrIdentityMismatch
	}
	return &claim, nil
}

func (td *TaskDir) readReleaseContext(ctx context.Context, dir string, claim *sessionclaim.SessionClaimRecord) (*sessionclaim.SessionReleaseRecord, error) {
	var release sessionclaim.SessionReleaseRecord
	if err := td.store.readRecord(filepath.Join(dir, claim.TaskID+".release.json"), &release); err != nil {
		return nil, td.store.visibleRecordRefusal(dir, err)
	}
	if err := sessionclaim.ValidateSessionReleaseRecord(&release); err != nil {
		return nil, td.store.visibleRecordRefusal(dir, recordfault.Content(err))
	}
	if release.TaskID != claim.TaskID || release.RootID != claim.RootID || release.Provider != claim.Provider || release.ConversationID != claim.ConversationID {
		return nil, td.store.visibleRecordRefusal(dir, taskfault.ErrIdentityMismatch)
	}
	if err := recordid.ValidateTaskID(claim.TaskID); err != nil {
		return nil, err
	}
	owner, run, err := td.store.beginTaskHandle(claim.TaskID, false)
	if task.RecordAbsent(err) {
		// A retired claimant stays released only when its retirement record
		// attests this exact recorded release; otherwise absence keeps its
		// existing meaning.
		retired, retiredErr := td.store.retiredSessionReleaseContext(ctx, &release)
		if retiredErr != nil {
			// An unreadable retirement record is a fault, never absence.
			return nil, retiredErr
		}
		if retired {
			return &release, nil
		}
	}
	if err != nil {
		return nil, err
	}
	// This handle belongs to this proof alone. Settle both descriptors
	// before the release can authorize another claim.
	err = owner.terminalProofContext(ctx, release.PredecessorEvidenceSHA256)
	if err = prooferr.JoinOutcome(err, run.Discard(), owner.admissionLock.CloseIdle()); err != nil {
		return nil, err
	}
	return &release, nil
}

// activeSessionOwnerContext names the task whose claim has no release, and
// reports whether the session holds any claim at all.
func (td *TaskDir) activeSessionOwnerContext(ctx context.Context, dir, provider, conversation string) (owner string, claimed bool, _ error) {
	f, err := td.store.openDir(dir)
	if err != nil {
		return "", false, err
	}
	entries, err := f.ReadDir(-1)
	err = errors.Join(err, f.Close())
	if err != nil {
		return "", false, err
	}
	if err = td.validateReleaseNames(dir, provider, conversation, entries); err != nil {
		return "", false, err
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), sessionClaimSuffix) {
			continue
		}
		claimed = true
		id := strings.TrimSuffix(entry.Name(), sessionClaimSuffix)
		claim, e := td.readClaim(dir, id, provider, conversation)
		if e != nil {
			return "", false, td.store.visibleRecordRefusal(dir, e)
		}
		_, e = td.readReleaseContext(ctx, dir, claim)
		if e == nil {
			continue
		}
		// Only a release that is plainly absent leaves the claim active. A
		// release whose proof could not be made durable is a fault.
		if !task.RecordAbsent(e) {
			return "", false, e
		}
		if owner != "" {
			return "", false, td.store.visibleRecordRefusal(dir, task.ErrInvariantFault)
		}
		owner = id
	}
	return owner, claimed, nil
}

func (td *TaskDir) ClaimSession(provider, conversation string) error {
	return td.ClaimSessionContext(context.Background(), provider, conversation)
}

func (td *TaskDir) ClaimSessionContext(ctx context.Context, provider, conversation string) error {
	if err := persisttime.Err(ctx); err != nil {
		return err
	}

	rec := sessionclaim.SessionClaimRecord{SchemaVersion: task.SchemaVersion, RootID: td.store.RootID, TaskID: td.TaskID, Provider: provider, ConversationID: conversation, ClaimedAt: persisttime.Timestamp()}
	if err := sessionclaim.ValidateSessionClaimRecord(&rec); err != nil {
		return err
	}
	req, _, err := td.PreparedRecords()
	if err != nil {
		return td.ProvePreparedRefusal(err)
	}
	if req.Provider != provider || (req.PriorSession != nil && req.PriorSession.ConversationID != conversation) {
		return td.ProvePreparedConflict(taskfault.ErrIdentityMismatch)
	}
	return td.withSessionContext(ctx, provider, conversation, func(dir string) error {
		return td.claimSessionRecordContext(ctx, dir, rec)
	})
}

func (td *TaskDir) terminalProofContext(ctx context.Context, digest string) (resultErr error) {
	if err := td.localSessionRunnerError(); err != nil {
		return err
	}
	if err := td.runLock.LockEXNonblockingContext(ctx); err != nil {
		return td.sessionProofAcquisitionError(ctx, digest, err)
	}
	defer func() { resultErr = errors.Join(resultErr, td.runLock.Unlock()) }()
	return td.terminalProofOwnedContext(ctx, digest)
}

// Only the run lease owner can prove a release. Lock contention permits
// advisory validation for diagnosis and never enters this path.
func (td *TaskDir) terminalProofOwnedContext(ctx context.Context, digest string) error {
	witness, err := td.sessionProofWitnessContext(ctx, digest, ProveControlReads)
	if err != nil {
		return err
	}
	// The release outlives the witness that authorizes it, so the witness is
	// proven durable first: the exact record, or the handoff family's
	// directory, whichever digest matched.
	if witness.record != "" {
		return td.acknowledgeRecord(witness.record)
	}
	if witness.directory == "" {
		return fmt.Errorf("%w: release proof has no witness", task.ErrInvariantFault)
	}
	return td.store.acknowledgeDirectory(filepath.Join(td.Dir, witness.directory))
}

// sessionProofWitness locates the record a release digest is proven by: one
// named record in the task directory, or a handoff family's directory.
type sessionProofWitness struct {
	record    string
	directory string
}

func (td *TaskDir) localSessionRunnerError() error {
	td.mu.Lock()
	defer td.mu.Unlock()
	if td.runnerLease == nil || td.runnerLease.state == nil {
		return nil
	}
	state := td.runnerLease.state
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.releaseErr != nil {
		return prooferr.Classify(task.ErrSessionBusy, state.releaseErr)
	}
	if !state.released {
		return task.ErrSessionBusy
	}
	return nil
}

func (td *TaskDir) sessionProofAcquisitionError(ctx context.Context, digest string, acquisitionErr error) error {
	labelled := &sessionProofLockError{cause: acquisitionErr}
	if !lockcontention.Only(acquisitionErr) {
		return labelled
	}
	// Start advisory validation only after the outcome name is already visible:
	// publication could otherwise occur between absence and consistency reads.
	// This restricts waiting, not the EX-held release's accepted proof families.
	present, presenceErr := td.store.exists(filepath.Join(td.Dir, "outcome.json"))
	if presenceErr != nil {
		return errors.Join(labelled, presenceErr)
	}
	if !present {
		return prooferr.Classify(task.ErrSessionBusy, fmt.Errorf("active runner: %w", acquisitionErr))
	}
	// Proof reads grant no release authority or durability acknowledgement.
	_, proofErr := td.sessionProofWitnessContext(ctx, digest, ObserveControlReads)
	return errors.Join(labelled, proofErr)
}

// sessionProofWitnessContext resolves immutable proof to the witness requiring a
// durability acknowledgement. Its caller must acquire run EX and validate again
// before acknowledging or releasing.
func (td *TaskDir) sessionProofWitnessContext(ctx context.Context, digest string, onRefusal ControlReading) (sessionProofWitness, error) {
	_, meta, spec, metaHash, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return sessionProofWitness{}, td.publicationRefusal(onRefusal, err)
	}
	winner, err := td.readWinnerContext(ctx, meta, spec, metaHash, onRefusal)
	if err == nil {
		if winner.EvidenceSHA256 == digest || winner.Payload.SHA256 == digest {
			return sessionProofWitness{record: "outcome.json"}, nil
		}
		// A handoff release is a valid proof even when the provider publishes
		// its terminal outcome after the release. Keep the recorded handoff
		// valid while outcome.json remains the terminal authority. The
		// release records the handoff digest, so the handoff is its witness.
		if directory, matchErr := td.handoffWitnessDirectoryContext(ctx, digest); matchErr != nil {
			return sessionProofWitness{}, matchErr
		} else if directory != "" {
			return sessionProofWitness{directory: directory}, nil
		}
		return sessionProofWitness{}, td.publicationRefusal(onRefusal, task.ErrEvidenceFault)
	}
	if !errors.Is(err, errNoOutcome) {
		return sessionProofWitness{}, err
	}
	exists, err := td.store.exists(filepath.Join(td.Dir, "outcome.json"))
	if err != nil {
		return sessionProofWitness{}, err
	}
	if exists {
		return sessionProofWitness{}, td.publicationRefusal(onRefusal, task.ErrEvidenceFault)
	}
	return td.unpublishedSessionWitness(ctx, digest, meta.Predicate, spec, metaHash, onRefusal)
}

func (td *TaskDir) unpublishedSessionWitness(ctx context.Context, digest string, predicate predicateref.PredicateRef, spec, metaHash string, onRefusal ControlReading) (sessionProofWitness, error) {
	directory, matchErr := td.handoffWitnessDirectoryContext(ctx, digest)
	if directory != "" {
		return sessionProofWitness{directory: directory}, nil
	}
	if prooferr.ContextInterruptionOnly(matchErr) {
		return sessionProofWitness{}, matchErr
	}
	seal, err := td.readSealForDecision(ctx, predicate, spec, metaHash, onRefusal)
	if err == nil && seal.ManifestSHA256 == digest {
		return sessionProofWitness{record: "provider.exit"}, nil
	}
	if matchErr != nil {
		if prooferr.DecisionIs(err, task.ErrNoSeal) {
			return sessionProofWitness{}, matchErr
		}
		return sessionProofWitness{}, prooferr.JoinOutcome(matchErr, err)
	}
	if err != nil {
		return sessionProofWitness{}, prooferr.Classify(task.ErrSessionBusy, err)
	}
	return sessionProofWitness{}, td.publicationRefusal(onRefusal, task.ErrSessionBusy)
}

// sessionProofLockError labels a failed acquisition without adding active
// session ownership as an independent cause. A plain ErrSessionBusy still means
// the claim/proof rules refused release, rather than temporary lock contention.
type sessionProofLockError struct{ cause error }

func (e *sessionProofLockError) Error() string {
	return fmt.Sprintf("%s: active runner: %v", task.ErrSessionBusy, e.cause)
}

func (*sessionProofLockError) DurabilityVerdict() {}

func (e *sessionProofLockError) Is(target error) bool {
	return target == task.ErrSessionBusy
}

func (e *sessionProofLockError) Unwrap() error { return e.cause }

// ReleaseSessionAfterTimeout transfers a continuation claim after a budget
// stop has a durable ended observation but before the provider can publish an
// outcome. The stop observation is the handoff proof; outcome.json remains the
// task-completion authority even if provider.exit was sealed in the crash
// window before publication.
func (td *TaskDir) ReleaseSessionAfterTimeout(provider, conversation string) error {
	return td.ReleaseSessionAfterTimeoutContext(context.Background(), provider, conversation)
}

func (td *TaskDir) ReleaseSessionAfterTimeoutContext(ctx context.Context, provider, conversation string) error {
	if err := persisttime.Err(ctx); err != nil {
		return err
	}

	digest, err := td.timeoutEvidenceDigest()
	if err != nil {
		return err
	}
	return td.ReleaseSessionContext(ctx, provider, conversation, digest)
}

func (td *TaskDir) ReleaseSession(provider, conversation, digest string) error {
	return td.ReleaseSessionContext(context.Background(), provider, conversation, digest)
}

func (td *TaskDir) ReleaseSessionContext(ctx context.Context, provider, conversation, digest string) error {
	if err := persisttime.Err(ctx); err != nil {
		return err
	}

	rec := sessionclaim.SessionReleaseRecord{SchemaVersion: task.SchemaVersion, RootID: td.store.RootID, TaskID: td.TaskID, Provider: provider, ConversationID: conversation, PredecessorEvidenceSHA256: digest, ReleasedAt: persisttime.Timestamp()}
	if err := sessionclaim.ValidateSessionReleaseRecord(&rec); err != nil {
		return err
	}
	return td.withSessionContext(ctx, provider, conversation, func(dir string) error {
		return td.releaseSessionRecordContext(ctx, dir, rec)
	})
}

func (td *TaskDir) releaseSessionRecordContext(ctx context.Context, dir string, rec sessionclaim.SessionReleaseRecord) error {
	claim, err := td.readClaim(dir, rec.TaskID, rec.Provider, rec.ConversationID)
	if err != nil {
		return td.store.visibleRecordRefusal(dir, err)
	}
	existing, err := td.readReleaseContext(ctx, dir, claim)
	if err == nil {
		return td.reconcileSessionReleaseContext(ctx, dir, existing, rec.PredecessorEvidenceSHA256)
	}
	// Only a plainly absent release permits a new one; a failed proof of an
	// existing release stays uncertain rather than reading as absence.
	if !task.RecordAbsent(err) {
		return err
	}
	owner, _, err := td.activeSessionOwnerContext(ctx, dir, rec.Provider, rec.ConversationID)
	if err != nil {
		return err
	}
	if owner != rec.TaskID {
		return task.ErrSessionBusy
	}
	// The release rests on the claims and releases just read, as a new
	// claim does: they are proven before the release is linked.
	if err := td.store.acknowledgeDirectory(dir); err != nil {
		return err
	}
	if err := td.terminalProofContext(ctx, rec.PredecessorEvidenceSHA256); err != nil {
		return err
	}
	return td.commitSessionReleaseContext(ctx, dir, rec)
}

func (td *TaskDir) reconcileSessionReleaseContext(ctx context.Context, dir string, existing *sessionclaim.SessionReleaseRecord, digest string) error {
	// Both the idempotent and conflicting retry depend on the release
	// read under this session lock, even if a later witness also exists.
	if err := td.store.acknowledgeDirectory(dir); err != nil {
		return err
	}
	if existing.PredecessorEvidenceSHA256 == digest {
		return nil
	}
	if directory, matchErr := td.handoffWitnessDirectoryContext(ctx, existing.PredecessorEvidenceSHA256); matchErr != nil {
		return matchErr
	} else if directory == "" {
		return task.ErrEvidenceFault
	}
	// A handoff can be recorded before the provider publishes its
	// terminal outcome, or before another compatible witness appears.
	// Accept the later digest as the same completed release after
	// validating it independently.
	return td.terminalProofContext(ctx, digest)
}

func (td *TaskDir) commitSessionReleaseContext(ctx context.Context, dir string, rec sessionclaim.SessionReleaseRecord) error {
	data, err := recordcodec.MarshalControl(rec)
	if err != nil {
		return err
	}
	_, cleanup, err := td.store.stageReaderContext(ctx, dir, rec.TaskID+".release.json", bytes.NewReader(data), td.store.faultInjector)
	return errors.Join(err, cleanup)
}

func (td *TaskDir) validateReleaseNames(dir, provider, conversation string, entries []os.DirEntry) error {
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".release.json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".release.json")
		if _, err := td.readClaim(dir, id, provider, conversation); err != nil {
			if recordfault.IOFailed(err) {
				return err
			}
			fault := prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("release without valid claim: %w", err))
			return td.store.visibleRecordRefusal(dir, fault)
		}
	}
	return nil
}

func (td *TaskDir) openSessionLock(dir string) (*filelease.LockFile, error) {
	f, err := td.store.openDir(dir)
	if err != nil {
		return nil, err
	}
	names, readErr := f.Readdirnames(-1)
	names = strayfile.Drop(f, names)
	if err = errors.Join(readErr, f.Close()); err != nil {
		return nil, err
	}
	// Only a folder without records gets its first lock. Records without a
	// lock are damage, and a file of another program is no record.
	if len(names) == 0 {
		return td.store.openLock(filepath.Join(dir, ".session.lock"), filelease.LockLevelSession)
	}
	return td.store.openExistingLock(filepath.Join(dir, ".session.lock"), filelease.LockLevelSession)
}

func (td *TaskDir) claimSessionRecordContext(ctx context.Context, dir string, rec sessionclaim.SessionClaimRecord) error {
	provider, conversation := rec.Provider, rec.ConversationID

	owner, claimed, e := td.activeSessionOwnerContext(ctx, dir, provider, conversation)
	if e != nil {
		return e
	}
	if claimed {
		// Every outcome below rests on the claims and releases just read: a
		// repeated claim, a refusal, or a new claim admitted because each
		// earlier one is released. They are proven before any of them, so a
		// crash cannot keep the new claim and drop a release it relied on.
		// A session without claims has nothing to prove.
		if e = td.store.acknowledgeDirectory(dir); e != nil {
			return e
		}
	}
	if owner == td.TaskID {
		return nil
	}
	if owner != "" {
		return task.ErrSessionBusy
	}
	old, claimErr := td.readClaim(dir, td.TaskID, provider, conversation)
	if claimErr == nil {
		// A released task cannot reclaim its predecessor's session.
		if _, e = td.readReleaseContext(ctx, dir, old); e == nil {
			return task.ErrSessionBusy
		}
		return e
	}
	if !task.RecordAbsent(claimErr) {
		return td.store.visibleRecordRefusal(dir, claimErr)
	}
	data, e := recordcodec.MarshalControl(rec)
	if e != nil {
		return e
	}
	_, cleanup, e := td.store.stageReaderContext(ctx, dir, td.TaskID+sessionClaimSuffix, bytes.NewReader(data), td.store.faultInjector)
	return errors.Join(e, cleanup)
}
