package taskdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/retention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/sessionclaim"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/disappearance"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retentionpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retirementmove"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retirementbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retirementobservation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stopinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"

	"golang.org/x/sys/unix"
)

// ErrTaskRetentionInactive means retirement was requested before the root
// activated TaskRetentionFeature.
var ErrTaskRetentionInactive = errors.New("task retention is not active for this state root")

// RetirementGuard supplies the eligibility facts owned outside task storage.
// RetireTaskContext calls it while the task exclusions are held, so it must
// not acquire this store's task locks.
type RetirementGuard interface {
	TaskRetirementFactsContext(ctx context.Context, id string) (retention.ExternalFacts, error)
}

// RetirementInjector is a per-store fault seam at the retirement-only
// filesystem steps. It changes no production policy.
type RetirementInjector interface {
	OnRetirementRename(source, target string) error
	OnRetirementBarrier(directory string) error
	OnRetirementReclaim(path string) error
}

// RetirementResult reports one retirement attempt. Retired means a valid
// retirement record exists for the task (now or from an earlier attempt).
// On uncertain durability only TaskID is returned, even on a resumed move.
type RetirementResult struct {
	TaskID   string
	Decision retention.Decision
	Retired  bool
	// Resumed means this call completed an interrupted earlier retirement.
	Resumed bool
	// CleanupPending means the retired directory awaits reclamation.
	CleanupPending bool
}

func (s *Store) taskRetentionActiveContext(ctx context.Context) (bool, error) {
	record, err := readStoreRootRecord(ctx, s)
	if err != nil {
		return false, err
	}
	return slices.Contains(record.RequiredFeatures, rootfeature.TaskRetentionFeature), nil
}

// EnableTaskRetentionContext activates TaskRetentionFeature once. Activation is
// one-way: binaries that do not know the feature refuse the root afterward.
// It requires the exclusive maintenance lease and never blocks for it.
func (s *Store) EnableTaskRetentionContext(ctx context.Context) (resultErr error) {
	if err := s.maintLock.LockEXNonblockingContext(ctx); err != nil {
		return err
	}
	defer s.finishConnectorMaintenance(&resultErr)
	if _, err := s.PinRootContext(ctx); err != nil {
		return err
	}
	record, err := readStoreRootRecord(ctx, s)
	if err != nil {
		return err
	}
	if slices.Contains(record.RequiredFeatures, rootfeature.TaskRetentionFeature) {
		return s.acknowledgeDirectory(s.Root)
	}
	record.RequiredFeatures = append(record.RequiredFeatures, rootfeature.TaskRetentionFeature)
	if err = s.replaceRootRecordOwnedContext(ctx, record); err != nil {
		return err
	}
	active, err := s.taskRetentionActiveContext(ctx)
	if err != nil {
		return err
	}
	if !active {
		return fmt.Errorf("%w: task retention activation was not observed", task.ErrInvariantFault)
	}
	return nil
}

// replaceRootRecordOwnedContext publishes record over root.json. The caller
// holds the exclusive maintenance lease.
func (s *Store) replaceRootRecordOwnedContext(ctx context.Context, record *rootrecord.RootRecord) (resultErr error) {
	data, err := recordcodec.MarshalControl(record)
	if err != nil {
		return err
	}
	id, err := randomid.NewRandomID()
	if err != nil {
		return err
	}
	name := "root-upgrade." + id + ".json"
	_, cleanupErr, writeErr := s.stageReaderOwnedContext(ctx, s.Root, name, bytes.NewReader(data), s.faultInjector)
	if err = errors.Join(writeErr, cleanupErr); err != nil {
		return err
	}
	parent, err := s.openDir(s.Root)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, parent.Close()) }()
	if err = unix.Renameat(int(parent.Fd()), name, int(parent.Fd()), "root.json"); err != nil {
		return err
	}
	if err = s.retirementBarrier(s.Root); err != nil {
		return recordfault.Barrier("root upgrade", err)
	}
	return nil
}

// ReadTaskRetirementContext returns the task's validated retirement record, or
// nil without error when none exists. It creates nothing.
func (s *Store) ReadTaskRetirementContext(ctx context.Context, id string) (*taskretirement.TaskRetirementRecord, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	data, err := s.readBytesContext(ctx, retentionpath.Record(s.Root, id), taskretirement.MaxTaskRetirementRecordSize)
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record taskretirement.TaskRetirementRecord
	if err = controlrecord.DecodeStrict(data, &record); err != nil {
		return nil, err
	}
	if err = retirementbinding.Validate(&record, s.RootID, id); err != nil {
		return nil, err
	}
	return &record, nil
}

// ClassifyTaskAbsence returns an ErrTaskPruned error only when err is the
// absence of the task or of files that vanished mid-read, its task directory
// is absent, and a valid retirement record for this root and ID exists. A
// failure to read or validate that record is never dropped: it is joined to
// the original absence as an evidence fault (an interruption stays an
// interruption). Without a record, err is returned unchanged.
func (s *Store) ClassifyTaskAbsence(ctx context.Context, id string, err error) error {
	if err == nil || !disappearance.Only(err) || recordid.ValidateTaskID(id) != nil {
		return err
	}
	retired, retiredErr := s.TaskRetiredContext(ctx, id)
	if retiredErr != nil {
		if prooferr.ContextInterruptionOnly(retiredErr) {
			return errors.Join(err, retiredErr)
		}
		return prooferr.JoinOutcome(err, prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("task %s retirement record: %w", id, retiredErr)))
	}
	if !retired {
		return err
	}
	return fmt.Errorf("%w: task %s", taskretirement.ErrTaskPruned, id)
}

// requireTaskNotRetiredContext reports the permanent ID fence as it reads
// now. It proves nothing, so only assessments and reports use it.
func (s *Store) requireTaskNotRetiredContext(ctx context.Context, id string) error {
	record, err := s.ReadTaskRetirementContext(ctx, id)
	if err != nil {
		return err
	}
	if record != nil {
		return fmt.Errorf("%w: task %s", taskretirement.ErrTaskPruned, id)
	}
	return nil
}

// proveTaskNotRetiredContext is the permanent ID fence for creation and
// launch permission, applied under their own admission exclusion. A record
// it refuses on is proven first: an interrupted retirement can leave it
// visible without its directory barrier. No record costs no barrier.
func (s *Store) proveTaskNotRetiredContext(ctx context.Context, id string) error {
	err := s.requireTaskNotRetiredContext(ctx, id)
	if !prooferr.DecisionIs(err, taskretirement.ErrTaskPruned) {
		return err
	}
	if ackErr := s.acknowledgeDirectory(retentionpath.Records(s.Root)); ackErr != nil {
		return ackErr
	}
	return err
}

// retiredSessionReleaseContext accepts a release whose claimant directory is
// gone only when the retirement record attests this exact release digest.
func (s *Store) retiredSessionReleaseContext(ctx context.Context, release *sessionclaim.SessionReleaseRecord) (bool, error) {
	present, err := s.entryExists(filepath.Join(s.Root, "tasks", release.TaskID))
	if err != nil && !task.RecordAbsent(err) {
		return false, err
	}
	if present {
		return false, nil
	}
	record, err := s.ReadTaskRetirementContext(ctx, release.TaskID)
	if err != nil || record == nil || record.SessionReleaseSHA256 == "" || record.RootID != release.RootID {
		return false, err
	}
	binding, err := taskretirement.TaskRetirementSessionReleaseSHA256(taskretirement.TaskRetirementSessionBinding{Provider: release.Provider, ConversationID: release.ConversationID, EvidenceSHA256: release.PredecessorEvidenceSHA256})
	if err != nil || binding != record.SessionReleaseSHA256 {
		return false, err
	}
	// Every caller claims or releases the session on this attestation, so
	// the retirement record is proven before it stands in for the claimant.
	if err = s.acknowledgeDirectory(retentionpath.Records(s.Root)); err != nil {
		return false, err
	}
	return true, nil
}

// AssessTaskRetirementContext decides eligibility passively: it creates no
// lock, memo, record or directory, and takes only existing task exclusions.
// The guard supplies external facts while those exclusions are held.
func (s *Store) AssessTaskRetirementContext(ctx context.Context, id string, cutoff time.Time, guard RetirementGuard) (_ retention.Decision, resultErr error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return retention.Decision{}, err
	}
	if guard == nil || ctx == nil {
		return retention.Decision{}, task.ErrInvalidPermit
	}
	if err := s.maintLock.LockSHNonblockingContext(ctx); err != nil {
		return retention.Decision{}, err
	}
	defer s.finishConnectorMaintenance(&resultErr)
	if err := s.requireTaskNotRetiredContext(ctx, id); err != nil {
		return retention.Decision{}, err
	}
	td, err := s.newTaskHandle(id, false)
	if err != nil {
		return retention.Decision{}, s.ClassifyTaskAbsence(ctx, id, err)
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	var decision retention.Decision
	err = td.withTaskObservationExclusionContext(ctx, false, false, func() error {
		facts, _, gatherErr := td.retirementFactsOwnedContext(ctx, false, nil, guard)
		decision = retention.Decide(facts, cutoff)
		return gatherErr
	})
	if closure, pending := retirementobservation.PendingClosure(err, err != nil && CleanupFault(err)); pending {
		return retention.Decide(retention.Facts{Closure: closure}, cutoff), nil
	}
	return decision, err
}

// retirementCandidate is every proven value the retirement record binds.
type retirementCandidate struct {
	requestSHA256   string
	metaSHA256      string
	closure         retirementClosure
	publication     taskretirement.TaskRetirementPublication
	outcomeEvidence string
	sessionRelease  string
	// sessionWitness is the terminal proof the release digest matched. The
	// released claim outlives the task, so retirement proves the witness
	// directory too before committing.
	sessionWitness sessionProofWitness
}

type retirementClosure struct {
	kind            executionclosure.ConnectorClosureKind
	reference       string
	referenceSHA256 string
	closedAt        time.Time
}

// retirementFactsOwnedContext gathers every task-storage fact while the
// caller holds admission, lifetime and run exclusions. A retiring caller
// passes its held session lease, if any; a passive assessment passes none.
func (td *TaskDir) retirementFactsOwnedContext(ctx context.Context, retiring bool, session *retirementSession, guard RetirementGuard) (retention.Facts, *retirementCandidate, error) {
	facts := retention.Facts{Closure: retention.ClosureUnproven}
	// A refused namespace is decisive and is read first: its partial
	// fragments have no provable closure.
	refusal, err := td.store.ReadNamespaceRefusalContext(ctx, td.TaskID)
	if err != nil {
		return facts, nil, err
	}
	facts.NamespaceRefusal = retirementobservation.Presence(refusal != nil)
	if refusal != nil {
		return facts, nil, nil
	}
	reading := ObserveControlReads
	if retiring {
		reading = ProveControlReads
	}
	closure, err := td.retirementClosureOwnedContext(ctx, reading)
	if err != nil || closure == nil {
		return facts, nil, err
	}
	facts.Closure, facts.ClosedAt = retention.ClosureExecuted, closure.closedAt
	if closure.kind == executionclosure.ConnectorClosureNeverStarted {
		facts.Closure = retention.ClosureNeverStarted
	}
	request, meta, specHash, metaHash, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return facts, nil, err
	}
	candidate := &retirementCandidate{requestSHA256: specHash, metaSHA256: metaHash, closure: *closure}
	publication, sealClosedAt, err := td.retirementPublicationOwnedContext(ctx, meta, specHash, metaHash, closure.kind == executionclosure.ConnectorClosureNeverStarted, candidate)
	if err != nil {
		return facts, nil, err
	}
	facts.Publication = publication
	if sealClosedAt.After(facts.ClosedAt) {
		facts.ClosedAt = sealClosedAt
	}
	candidate.closure.closedAt = facts.ClosedAt
	if err = retirementobservation.Bindings(request, &facts); err != nil {
		return facts, nil, err
	}
	facts.Session, err = td.retirementSessionOwnedContext(ctx, request, retiring, session, candidate)
	if err != nil {
		return facts, nil, err
	}
	facts.External, err = guard.TaskRetirementFactsContext(ctx, td.TaskID)
	if err != nil {
		return facts, nil, err
	}
	return facts, candidate, ctx.Err()
}

// retirementClosureOwnedContext reuses the owned closure decision, then reads
// the referenced canonical record for the closure time. A retirement proves
// the closure's evidence durable; an assessment only observes it and issues
// no barrier. It never records a memo.
func (td *TaskDir) retirementClosureOwnedContext(ctx context.Context, reading ControlReading) (*retirementClosure, error) {
	proof, err := td.connectorClosureOwnedContext(ctx, reading, nil)
	if err != nil || proof == nil {
		return nil, err
	}
	if proof.Kind == executionclosure.ConnectorClosureNeverStarted {
		return td.neverStartedRetirementClosureContext(ctx, proof)
	}
	evidence, err := lifetimeread.LoadEvidence(ctx, td)
	if err != nil {
		return nil, err
	}
	lifetime, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil {
		return nil, err
	}
	candidate, err := executionclosure.Native(lifetime, evidence)
	if err != nil {
		return nil, err
	}
	data, err := td.store.readBytesContext(ctx, filepath.Join(td.Dir, candidate.Reference), controlrecord.MaxControlRecordSize)
	if err != nil {
		return nil, err
	}
	if candidate.Kind != proof.Kind || taskdigest.ComputeSHA256(data) != proof.ReferenceSHA256 {
		return nil, fmt.Errorf("%w: closure reference changed under task exclusions", task.ErrEvidenceFault)
	}
	closedAt, err := retirementbinding.LifetimeClosedAt(evidence)
	if err != nil {
		return nil, err
	}
	return &retirementClosure{kind: proof.Kind, reference: candidate.Reference, referenceSHA256: proof.ReferenceSHA256, closedAt: closedAt}, nil
}

func (td *TaskDir) neverStartedRetirementClosureContext(ctx context.Context, proof *executionclosure.ConnectorExecutionClosure) (*retirementClosure, error) {
	// The refusal is compared with the reference of the closure decision. A
	// retirement's closure proof already made it durable; neither path issues
	// a barrier here.
	name, digest, err := td.findPermanentLaunchRefusalContext(ctx)
	if err != nil {
		return nil, err
	}
	if name == "outcome.json" || digest != proof.ReferenceSHA256 {
		return nil, fmt.Errorf("%w: launch refusal changed under task exclusions", task.ErrEvidenceFault)
	}
	refusal, err := td.ReadStopRequest(strings.TrimSuffix(filepath.Base(name), stopinventory.RequestSuffix))
	if err != nil {
		return nil, err
	}
	requestedAt, err := retirementbinding.LatestTimestamp(refusal.RequestedAt)
	if err != nil {
		return nil, err
	}
	return &retirementClosure{kind: proof.Kind, reference: name, referenceSHA256: digest, closedAt: requestedAt}, ctx.Err()
}

// retirementPublicationOwnedContext classifies publication with the canonical
// outcome and seal readers. Malformed or contradictory evidence is Invalid.
// A failed read leaves the publication unknown.
func (td *TaskDir) retirementPublicationOwnedContext(ctx context.Context, meta *taskmeta.MetaRecord, specHash, metaHash string, neverStarted bool, candidate *retirementCandidate) (retention.Publication, time.Time, error) {
	outcome, err := td.readWinnerContext(ctx, meta, specHash, metaHash, ObserveControlReads)
	if err == nil {
		return td.publishedRetirementContext(ctx, meta, specHash, metaHash, outcome, candidate)
	}
	if !errors.Is(err, errNoOutcome) {
		return retirementobservation.InvalidPublication(err)
	}
	_, err = td.readSealContext(ctx, meta.Predicate, specHash, metaHash)
	if err == nil {
		return retention.PublicationSealedUnpublished, time.Time{}, nil
	}
	if !prooferr.DecisionIs(err, task.ErrNoSeal) {
		return retirementobservation.InvalidPublication(err)
	}
	unselected, err := td.taskRecordsAbsentContext(ctx, "result.txt", "publish.reject")
	if err != nil {
		return retention.PublicationUnknown, time.Time{}, err
	}
	if !unselected {
		return retention.PublicationInvalid, time.Time{}, nil
	}
	if neverStarted {
		candidate.publication = taskretirement.TaskRetirementNeverStarted
		return retention.PublicationNeverStarted, time.Time{}, nil
	}
	candidate.publication = taskretirement.TaskRetirementUnpublished
	return retention.PublicationClosedUnsealed, time.Time{}, nil
}

func (td *TaskDir) publishedRetirementContext(ctx context.Context, meta *taskmeta.MetaRecord, specHash, metaHash string, outcome *taskoutcome.OutcomeRecord, candidate *retirementCandidate) (retention.Publication, time.Time, error) {
	publication, verdict, valid := retirementobservation.Published(outcome.Verdict)
	if !valid {
		return retention.PublicationInvalid, time.Time{}, nil
	}
	// The winner reader already validated the sealed manifest; the seal is
	// read again only for its closure time.
	seal, err := td.readSealMetadata(ctx, meta.Predicate, specHash, metaHash)
	if err != nil {
		return retirementobservation.InvalidPublication(err)
	}
	closedAt, err := retirementbinding.LatestTimestamp(seal.ClosedAt)
	if err != nil {
		return retirementobservation.InvalidPublication(err)
	}
	candidate.publication, candidate.outcomeEvidence = verdict, outcome.EvidenceSHA256
	return publication, closedAt, nil
}

// retirementSession is the held session lease of a retiring claimant.
type retirementSession struct {
	dir  string
	lock *filelease.LockFile
}

// retirementSessionOwnedContext classifies the task's own continuation claim.
// A release counts only when its recorded digest is a valid terminal proof
// under the existing accepted-proof families; the run lease is already held.
func (td *TaskDir) retirementSessionOwnedContext(ctx context.Context, request *taskspec.TaskRecord, retiring bool, held *retirementSession, candidate *retirementCandidate) (retention.Session, error) {
	if request.PriorSession == nil {
		return retention.SessionNone, nil
	}
	provider, conversation := request.Provider, request.PriorSession.ConversationID
	dir := td.sessionDirectory(provider, conversation)
	claim, err := td.readClaim(dir, td.TaskID, provider, conversation)
	if task.RecordAbsent(err) {
		return retention.SessionNone, nil
	}
	if err != nil {
		return retention.SessionUnknown, err
	}
	session, release, witness, err := td.retirementReleaseContext(ctx, dir, claim)
	if err != nil || session != retention.SessionReleased {
		return session, err
	}
	if retiring && (held == nil || held.dir != dir) {
		// Retirement validates a release only under that session's lease.
		return retention.SessionUnknown, nil
	}
	binding, err := taskretirement.TaskRetirementSessionReleaseSHA256(taskretirement.TaskRetirementSessionBinding{Provider: provider, ConversationID: conversation, EvidenceSHA256: release.PredecessorEvidenceSHA256})
	if err != nil {
		return retirementobservation.MismatchedRelease(err)
	}
	candidate.sessionRelease, candidate.sessionWitness = binding, witness
	return retention.SessionReleased, nil
}

// retirementReleaseContext classifies the recorded release of claim. A release
// that is invalid, foreign to the claim or not backed by an accepted terminal
// proof is a mismatch. An unreadable witness leaves the release unknown.
func (td *TaskDir) retirementReleaseContext(ctx context.Context, dir string, claim *sessionclaim.SessionClaimRecord) (retention.Session, *sessionclaim.SessionReleaseRecord, sessionProofWitness, error) {
	var release sessionclaim.SessionReleaseRecord
	err := td.store.readRecordContext(ctx, filepath.Join(dir, claim.TaskID+".release.json"), &release)
	if task.RecordAbsent(err) {
		return retention.SessionReleasePending, nil, sessionProofWitness{}, nil
	}
	if err != nil {
		return retention.SessionUnknown, nil, sessionProofWitness{}, err
	}
	matches := release.TaskID == claim.TaskID && release.RootID == claim.RootID && release.Provider == claim.Provider && release.ConversationID == claim.ConversationID
	if err = sessionclaim.ValidateSessionReleaseRecord(&release); err == nil && !matches {
		err = taskfault.ErrIdentityMismatch
	}
	var witness sessionProofWitness
	if err == nil {
		witness, err = td.sessionProofWitnessContext(ctx, release.PredecessorEvidenceSHA256, ObserveControlReads)
	}
	if err != nil {
		session, mismatchErr := retirementobservation.MismatchedRelease(err)
		return session, nil, sessionProofWitness{}, mismatchErr
	}
	return retention.SessionReleased, &release, witness, nil
}

// RetireTaskContext retires one task whose eligibility is proven again under
// its exclusions, in the order maintenance SH, session EX (claimants only),
// namespace-mutation SH, per-ID namespace EX, admission EX, lifetime EX and
// run EX. It commits the create-once retirement record and then renames the
// task directory into retention trash on the same filesystem. A rerun
// completes an interrupted retirement or reports the conflict that stops it.
// The caller activates TaskRetentionFeature first.
func (s *Store) RetireTaskContext(ctx context.Context, id string, cutoff time.Time, guard RetirementGuard) (result RetirementResult, resultErr error) {
	result.TaskID = id
	if err := recordid.ValidateTaskID(id); err != nil {
		return result, err
	}
	if guard == nil || ctx == nil {
		return result, task.ErrInvalidPermit
	}
	active, err := s.taskRetentionActiveContext(ctx)
	if err != nil {
		return result, err
	}
	if !active {
		return result, ErrTaskRetentionInactive
	}
	return s.retireTaskContext(ctx, id, cutoff, guard, true)
}

// ProveTaskRetirementContext decides eligibility exactly as RetireTaskContext
// does, under the same exclusions and with the same proofs of the closure,
// the task records and a released claim's session directory, and commits
// nothing. The first apply calls it before the one-way activation of
// TaskRetentionFeature, so the root is never activated for a retirement its
// evidence cannot carry. It does not require the feature. A task that already
// has a retirement record is ErrTaskPruned.
func (s *Store) ProveTaskRetirementContext(ctx context.Context, id string, cutoff time.Time, guard RetirementGuard) (retention.Decision, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return retention.Decision{}, err
	}
	if guard == nil || ctx == nil {
		return retention.Decision{}, task.ErrInvalidPermit
	}
	result, err := s.retireTaskContext(ctx, id, cutoff, guard, false)
	if err != nil {
		return retention.Decision{}, err
	}
	return result.Decision, nil
}

// retireTaskContext takes the retirement exclusions and decides. With commit
// it retires an eligible task or resumes a recorded retirement; without, it
// stops after the proofs.
func (s *Store) retireTaskContext(ctx context.Context, id string, cutoff time.Time, guard RetirementGuard, commit bool) (result RetirementResult, resultErr error) {
	result.TaskID = id
	if err := s.maintLock.LockSHNonblockingContext(ctx); err != nil {
		return retirementBusy(result, cutoff, err)
	}
	defer func() {
		resultErr = prooferr.JoinOutcome(resultErr, s.maintLock.Unlock())
		if errors.Is(resultErr, prooferr.ErrUncertainDurability) {
			result = RetirementResult{TaskID: id}
		}
	}()
	record, err := s.ReadTaskRetirementContext(ctx, id)
	if err != nil {
		return result, err
	}
	if record != nil {
		if !commit {
			return result, fmt.Errorf("%w: task %s", taskretirement.ErrTaskPruned, id)
		}
		return s.resumeRetirementContext(ctx, record, cutoff)
	}
	td, request, err := s.openRetirementCandidateContext(ctx, id)
	if err != nil {
		return result, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	session, err := s.acquireRetirementSessionContext(ctx, td, request)
	if err != nil {
		return retirementBusy(result, cutoff, err)
	}
	if session != nil {
		defer func() { resultErr = errors.Join(resultErr, session.lock.Close()) }()
	}
	return s.retireUnderNamespaceContext(ctx, td, session, cutoff, guard, commit)
}

func retirementBusy(result RetirementResult, cutoff time.Time, err error) (RetirementResult, error) {
	if retirementobservation.Busy(err, err != nil && CleanupFault(err)) {
		result.Decision = retention.Decide(retention.Facts{Closure: retention.ClosureOwnerBusy}, cutoff)
		return result, nil
	}
	return result, err
}

// openRetirementCandidateContext opens an existing task and reads its request
// only to locate a session claim; eligibility is proven later under locks.
func (s *Store) openRetirementCandidateContext(ctx context.Context, id string) (*TaskDir, *taskspec.TaskRecord, error) {
	td, err := s.newTaskHandle(id, false)
	if err != nil {
		if task.RecordAbsent(err) {
			trashed, trashErr := s.entryExists(retentionpath.Entry(s.Root, id))
			if trashErr != nil && !task.RecordAbsent(trashErr) {
				return nil, nil, prooferr.JoinOutcome(err, fmt.Errorf("check retirement trash: %w", trashErr))
			}
			if trashed {
				return nil, nil, fmt.Errorf("%w: retired directory without retirement record", taskretirement.ErrTaskRetirementConflict)
			}
		}
		return nil, nil, err
	}
	identity, err := td.recordedTaskIdentityContext(ctx)
	if task.RecordAbsent(err) {
		// A partial task without a request has no claim; the owned proof
		// decides its closure.
		return td, nil, nil
	}
	if err != nil {
		return nil, nil, errors.Join(err, td.Close())
	}
	return td, &identity.request, nil
}

// acquireRetirementSessionContext takes the existing session lease of a task
// that holds a continuation claim. It never creates a session directory or
// lock; a busy lease is reported as busy, never waited for.
func (s *Store) acquireRetirementSessionContext(ctx context.Context, td *TaskDir, request *taskspec.TaskRecord) (*retirementSession, error) {
	if request == nil || request.PriorSession == nil {
		return nil, nil
	}
	dir := td.sessionDirectory(request.Provider, request.PriorSession.ConversationID)
	present, err := s.entryExists(filepath.Join(dir, td.TaskID+sessionClaimSuffix))
	if task.RecordAbsent(err) || (err == nil && !present) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	lock, err := s.openExistingLock(filepath.Join(dir, ".session.lock"), filelease.LockLevelSession)
	if err != nil {
		return nil, err
	}
	if err = lock.LockEXNonblockingContext(ctx); err != nil {
		return nil, errors.Join(err, lock.Close())
	}
	return &retirementSession{dir: dir, lock: lock}, nil
}

// retireUnderNamespaceContext takes the namespace leases, rechecks the
// retirement record under the per-ID lease, and decides under the task
// exclusions. It retires only with commit. A failed proof returns no
// decision beside its error.
func (s *Store) retireUnderNamespaceContext(ctx context.Context, td *TaskDir, session *retirementSession, cutoff time.Time, guard RetirementGuard, commit bool) (result RetirementResult, resultErr error) {
	result.TaskID = td.TaskID
	ancestors, err := s.beginConnectorMutationContext(ctx, false)
	if err != nil {
		return retirementBusy(result, cutoff, err)
	}
	defer s.finishConnectorAncestors(&resultErr, ancestors)
	namespace, err := s.taskNamespaceContext(ctx, td.TaskID)
	if err != nil {
		return retirementBusy(result, cutoff, err)
	}
	defer s.finishCreationNamespace(&resultErr, namespace)
	record, err := s.ReadTaskRetirementContext(ctx, td.TaskID)
	if err != nil {
		return result, err
	}
	if record != nil {
		// Another retirement committed before this one held the ID.
		if !commit {
			return result, fmt.Errorf("%w: task %s", taskretirement.ErrTaskPruned, td.TaskID)
		}
		return s.resumeRetirementOwnedContext(ctx, record, cutoff)
	}
	var decision retention.Decision
	err = td.withTaskObservationExclusionContext(ctx, false, false, func() error {
		facts, candidate, gatherErr := td.retirementFactsOwnedContext(ctx, true, session, guard)
		if gatherErr != nil {
			return gatherErr
		}
		decision = retention.Decide(facts, cutoff)
		if !decision.Eligible {
			return nil
		}
		if proofErr := s.proveRetirementCandidateOwned(td, candidate, session); proofErr != nil || !commit {
			return proofErr
		}
		return s.commitRetirementOwnedContext(ctx, td, candidate)
	})
	if closure, pending := retirementobservation.PendingClosure(err, err != nil && CleanupFault(err)); pending {
		result.Decision = retention.Decide(retention.Facts{Closure: closure}, cutoff)
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.Decision = decision
	result.Retired = commit && decision.Eligible
	result.CleanupPending = result.Retired
	return result, nil
}

// proveRetirementCandidateOwned makes durable what an eligible decision read
// outside the closure proof. Retirement is irreversible and decided on the
// publication records, which a late collection may have linked without its
// barrier, and on a released claim, whose retained proof is deleted with the
// task while its session directory lives on.
func (s *Store) proveRetirementCandidateOwned(td *TaskDir, candidate *retirementCandidate, session *retirementSession) error {
	if candidate == nil || candidate.publication == "" {
		return fmt.Errorf("%w: eligible retirement without a complete candidate", task.ErrInvariantFault)
	}
	if err := s.acknowledgeDirectory(td.Dir); err != nil {
		return err
	}
	if candidate.sessionRelease == "" {
		return nil
	}
	if session == nil {
		return fmt.Errorf("%w: released claim without its session lease", task.ErrInvariantFault)
	}
	// A witness record lives in the task directory, proven above; a handoff
	// witness family has its own directory.
	if candidate.sessionWitness.directory != "" {
		if err := s.acknowledgeDirectory(filepath.Join(td.Dir, candidate.sessionWitness.directory)); err != nil {
			return err
		}
	}
	return s.acknowledgeDirectory(session.dir)
}

// commitRetirementOwnedContext runs under every retirement exclusion, after
// proveRetirementCandidateOwned accepted the candidate. The record is
// committed and the directory leaves the task namespace.
func (s *Store) commitRetirementOwnedContext(ctx context.Context, td *TaskDir, candidate *retirementCandidate) error {
	source, err := s.retirementSourceContext(ctx, td.TaskID)
	if err != nil {
		return err
	}
	record := taskretirement.TaskRetirementRecord{
		SchemaVersion:          task.SchemaVersion,
		RootID:                 s.RootID,
		TaskID:                 td.TaskID,
		RequestSHA256:          candidate.requestSHA256,
		MetaSHA256:             candidate.metaSHA256,
		ClosureKind:            string(candidate.closure.kind),
		ClosureReference:       candidate.closure.reference,
		ClosureReferenceSHA256: candidate.closure.referenceSHA256,
		Publication:            candidate.publication,
		OutcomeEvidenceSHA256:  candidate.outcomeEvidence,
		SessionReleaseSHA256:   candidate.sessionRelease,
		Source:                 source,
		ClosedAt:               candidate.closure.closedAt.UTC().Format(time.RFC3339Nano),
		RetiredAt:              persisttime.Timestamp(),
	}
	if err = retirementbinding.Validate(&record, s.RootID, td.TaskID); err != nil {
		return err
	}
	data, err := recordcodec.MarshalControl(record)
	if err != nil {
		return err
	}
	if len(data) > taskretirement.MaxTaskRetirementRecordSize {
		return controlrecord.ErrControlRecordTooBig
	}
	directory := retentionpath.Records(s.Root)
	if err = s.mkdirContext(ctx, directory, s.faultInjector); err != nil {
		return err
	}
	if err = s.commitConnectorRecordContext(ctx, directory, retentionpath.Filename(td.TaskID), data); err != nil {
		return err
	}
	return s.moveRetiredTaskOwnedContext(ctx, td.TaskID, record.Source)
}

func (s *Store) retirementSourceContext(ctx context.Context, id string) (source taskretirement.TaskRetirementSource, resultErr error) {
	tasks, err := s.openDir(filepath.Join(s.Root, "tasks"))
	if err != nil {
		return taskretirement.TaskRetirementSource{}, err
	}
	defer func() {
		resultErr = prooferr.JoinOutcome(resultErr, tasks.Close())
		if resultErr != nil {
			source = taskretirement.TaskRetirementSource{}
		}
	}()
	return retirementmove.Capture(ctx, tasks, id)
}

// moveRetiredTaskOwnedContext renames the exact recorded task directory into
// trash. The caller holds the per-ID namespace lease, so only this owner
// creates or removes the trash entry. Both parents are barriered afterward.
func (s *Store) moveRetiredTaskOwnedContext(ctx context.Context, id string, source taskretirement.TaskRetirementSource) (resultErr error) {
	trashPath := retentionpath.Removed(s.Root)
	if err := s.mkdirContext(ctx, trashPath, s.faultInjector); err != nil {
		return err
	}
	tasksPath := filepath.Join(s.Root, "tasks")
	tasks, err := s.openDir(tasksPath)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, tasks.Close()) }()
	trash, err := s.openDir(trashPath)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, trash.Close()) }()
	if err = retirementmove.Rename(ctx, tasks, trash, id, source, func() error {
		return s.retirementHook(func(injector RetirementInjector) error {
			return injector.OnRetirementRename(filepath.Join(tasksPath, id), filepath.Join(trashPath, id))
		})
	}); err != nil {
		return err
	}
	return s.barrierRetirementParents()
}

func (s *Store) barrierRetirementParents() error {
	for _, directory := range []string{filepath.Join(s.Root, "tasks"), retentionpath.Removed(s.Root)} {
		if err := s.acknowledgeRetirementDirectory(directory); err != nil {
			return err
		}
	}
	return nil
}

// proveRetirementCommitted barriers the retirement record's directory and
// both rename parents. Reclamation requires it before deleting anything: the
// retirement that moved the entry may have returned before either was proven.
func (s *Store) proveRetirementCommitted() error {
	if err := s.acknowledgeRetirementDirectory(retentionpath.Records(s.Root)); err != nil {
		return err
	}
	return s.barrierRetirementParents()
}

// acknowledgeRetirementDirectory barriers one retention-owned directory and
// classifies a failed barrier as uncertain durability.
func (s *Store) acknowledgeRetirementDirectory(directory string) error {
	if err := s.retirementBarrier(directory); err != nil {
		return recordfault.Barrier("task retirement", err)
	}
	return nil
}

func (s *Store) retirementHook(call func(RetirementInjector) error) error {
	if injector, ok := s.faultInjector.(RetirementInjector); ok {
		return call(injector)
	}
	return nil
}

func (s *Store) retirementBarrier(directory string) error {
	if err := s.retirementHook(func(injector RetirementInjector) error { return injector.OnRetirementBarrier(directory) }); err != nil {
		return err
	}
	return s.barrierDir(directory)
}

// resumeRetirementContext takes the namespace leases for an ID that already
// has a retirement record and completes or reports that retirement.
func (s *Store) resumeRetirementContext(ctx context.Context, record *taskretirement.TaskRetirementRecord, cutoff time.Time) (result RetirementResult, resultErr error) {
	result.TaskID = record.TaskID
	ancestors, err := s.beginConnectorMutationContext(ctx, false)
	if err != nil {
		return retirementBusy(result, cutoff, err)
	}
	defer s.finishConnectorAncestors(&resultErr, ancestors)
	namespace, err := s.taskNamespaceContext(ctx, record.TaskID)
	if err != nil {
		return retirementBusy(result, cutoff, err)
	}
	defer s.finishCreationNamespace(&resultErr, namespace)
	return s.resumeRetirementOwnedContext(ctx, record, cutoff)
}

// resumeRetirementOwnedContext requires the per-ID namespace lease. The record
// is barriered again before any further step because its earlier commit may
// have returned before durability was proven.
func (s *Store) resumeRetirementOwnedContext(ctx context.Context, record *taskretirement.TaskRetirementRecord, cutoff time.Time) (RetirementResult, error) {
	if err := s.retirementBarrier(retentionpath.Records(s.Root)); err != nil {
		return RetirementResult{TaskID: record.TaskID}, recordfault.Barrier("task retirement record", err)
	}
	result := RetirementResult{TaskID: record.TaskID, Decision: retention.Eligible(), Retired: true}
	source, err := s.entryExists(filepath.Join(s.Root, "tasks", record.TaskID))
	if err != nil && !task.RecordAbsent(err) {
		return result, err
	}
	trashed, err := s.entryExists(retentionpath.Entry(s.Root, record.TaskID))
	if err != nil && !task.RecordAbsent(err) {
		return result, err
	}
	switch {
	case source && trashed:
		return result, fmt.Errorf("%w: task directory and retired directory both exist", taskretirement.ErrTaskRetirementConflict)
	case !source:
		result.CleanupPending = trashed
		if trashed {
			return result, s.barrierRetirementParents()
		}
		return result, nil
	}
	return s.resumeRetirementMove(ctx, record, result, cutoff)
}

// The caller still holds the namespace lease and has proven that only the
// source exists. Recheck its identity before taking the task exclusions.
func (s *Store) resumeRetirementMove(ctx context.Context, record *taskretirement.TaskRetirementRecord, result RetirementResult, cutoff time.Time) (RetirementResult, error) {
	observed, err := s.retirementSourceContext(ctx, record.TaskID)
	if err != nil {
		return result, err
	}
	if observed != record.Source {
		return result, fmt.Errorf("%w: task directory identity changed", taskretirement.ErrTaskRetirementConflict)
	}
	td, err := s.newTaskHandle(record.TaskID, false)
	if err != nil {
		return result, err
	}
	err = td.withTaskObservationExclusionContext(ctx, false, false, func() error {
		return s.moveRetiredTaskOwnedContext(ctx, record.TaskID, record.Source)
	})
	err = errors.Join(err, td.Close())
	if closure, pending := retirementobservation.PendingClosure(err, err != nil && CleanupFault(err)); pending {
		result.Decision = retention.Decide(retention.Facts{Closure: closure}, cutoff)
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.Resumed, result.CleanupPending = true, true
	return result, nil
}
