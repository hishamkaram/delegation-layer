package taskdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/retention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"golang.org/x/sys/unix"
)

// Task retention owns three root-level names. Retirement records live outside
// tasks/ so an absent task directory is classified only through a record, and
// trash lives outside tasks/ so no task scan ever enumerates a removed tree.
const (
	retentionDirectoryName = ".retention"
	retentionIDsName       = "ids"
	retentionTrashName     = "trash"
)

var (
	// ErrTaskRetentionInactive means retirement was requested before the root
	// activated TaskRetentionFeature.
	ErrTaskRetentionInactive = errors.New("task retention is not active for this state root")
	// ErrTaskRetirementConflict means retirement evidence contradicts the
	// observed directories. Everything is preserved for inspection; nothing is
	// renamed or removed.
	ErrTaskRetirementConflict = errors.New("task retirement evidence conflicts with the state root; preserved for inspection")
)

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
type RetirementResult struct {
	TaskID   string
	Decision retention.Decision
	Retired  bool
	// Resumed means this call completed an interrupted earlier retirement.
	Resumed bool
	// CleanupPending means the retired directory awaits reclamation.
	CleanupPending bool
}

// ReclaimPending names a trash entry that was preserved, with a stable reason.
type ReclaimPending struct {
	Name   string
	Reason string
}

const (
	ReclaimPendingBusy             = "busy"
	ReclaimPendingRecordMissing    = "retirement_record_missing"
	ReclaimPendingRecordUnreadable = "retirement_record_unreadable"
	ReclaimPendingIdentityMismatch = "identity_mismatch"
	ReclaimPendingUnrecognized     = "unrecognized_entry"
)

// ReclaimResult lists reclaimed task IDs and preserved entries of one bounded
// pass. Last is the greatest entry name the pass visited; More reports that
// entries sorting after Last remain unvisited.
type ReclaimResult struct {
	Reclaimed []string
	Pending   []ReclaimPending
	Last      string
	More      bool
}

func (s *Store) retentionPath(parts ...string) string {
	return filepath.Join(append([]string{s.Root, retentionDirectoryName}, parts...)...)
}

func (s *Store) retirementRecordPath(id string) string {
	return s.retentionPath(retentionIDsName, id+".json")
}

func (s *Store) taskRetentionActiveContext(ctx context.Context) (bool, error) {
	record, err := readStoreRootRecord(ctx, s)
	if err != nil {
		return false, err
	}
	return slices.Contains(record.RequiredFeatures, task.TaskRetentionFeature), nil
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
	if slices.Contains(record.RequiredFeatures, task.TaskRetentionFeature) {
		return s.barrierDir(s.Root)
	}
	record.RequiredFeatures = append(record.RequiredFeatures, task.TaskRetentionFeature)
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
func (s *Store) replaceRootRecordOwnedContext(ctx context.Context, record *task.RootRecord) (resultErr error) {
	data, err := marshalControlRecord(record)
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
	if err = s.barrierDir(s.Root); err != nil {
		return fmt.Errorf("%w: root upgrade: %w", task.ErrUncertainDurability, err)
	}
	return nil
}

// ReadTaskRetirementContext returns the task's validated retirement record, or
// nil without error when none exists. It creates nothing.
func (s *Store) ReadTaskRetirementContext(ctx context.Context, id string) (*task.TaskRetirementRecord, error) {
	if err := task.ValidateTaskID(id); err != nil {
		return nil, err
	}
	data, err := s.readBytesContext(ctx, s.retirementRecordPath(id), task.MaxTaskRetirementRecordSize)
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record task.TaskRetirementRecord
	if err = task.DecodeStrict(data, &record); err != nil {
		return nil, err
	}
	if err = s.validateTaskRetirement(&record, id); err != nil {
		return nil, err
	}
	return &record, nil
}

func (s *Store) validateTaskRetirement(record *task.TaskRetirementRecord, id string) error {
	if err := task.ValidateTaskRetirementRecord(record); err != nil {
		return err
	}
	if record.RootID != s.RootID || record.TaskID != id {
		return task.ErrIdentityMismatch
	}
	kind := ConnectorClosureKind(record.ClosureKind)
	switch kind {
	case ConnectorClosureRegisteredNative, ConnectorClosureRegisteredRecovered, ConnectorClosureLegacyPreviousBoot, ConnectorClosureUnregisteredRecovered, ConnectorClosureNeverStarted:
	default:
		return fmt.Errorf("%w: task retirement closure kind %q", task.ErrInvalidEnum, record.ClosureKind)
	}
	if (kind == ConnectorClosureNeverStarted) != (record.Publication == task.TaskRetirementNeverStarted) {
		return fmt.Errorf("%w: task retirement publication contradicts closure", task.ErrEvidenceFault)
	}
	return nil
}

// ClassifyTaskAbsence returns an ErrTaskPruned error only when err is the
// absence of the task or of files that vanished mid-read, its task directory
// is absent, and a valid retirement record for this root and ID exists. A
// failure to read or validate that record is never dropped: it is joined to
// the original absence as an evidence fault (an interruption stays an
// interruption). Without a record, err is returned unchanged.
func (s *Store) ClassifyTaskAbsence(ctx context.Context, id string, err error) error {
	if err == nil || !taskDisappearance(err) || task.ValidateTaskID(id) != nil {
		return err
	}
	retired, retiredErr := s.TaskRetiredContext(ctx, id)
	if retiredErr != nil {
		if observationInterrupted(retiredErr) {
			return errors.Join(err, retiredErr)
		}
		return errors.Join(err, fmt.Errorf("%w: task %s retirement record: %w", task.ErrEvidenceFault, id, retiredErr))
	}
	if !retired {
		return err
	}
	return fmt.Errorf("%w: task %s", task.ErrTaskPruned, id)
}

// requireTaskNotRetiredContext is the permanent ID fence. Creation and launch
// permission apply it while holding their own admission exclusion.
func (s *Store) requireTaskNotRetiredContext(ctx context.Context, id string) error {
	record, err := s.ReadTaskRetirementContext(ctx, id)
	if err != nil {
		return err
	}
	if record != nil {
		return fmt.Errorf("%w: task %s", task.ErrTaskPruned, id)
	}
	return nil
}

// retiredSessionReleaseContext accepts a release whose claimant directory is
// gone only when the retirement record attests this exact release digest.
func (s *Store) retiredSessionReleaseContext(ctx context.Context, release *task.SessionReleaseRecord) (bool, error) {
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
	binding, err := task.TaskRetirementSessionReleaseSHA256(task.TaskRetirementSessionBinding{Provider: release.Provider, ConversationID: release.ConversationID, EvidenceSHA256: release.PredecessorEvidenceSHA256})
	if err != nil {
		return false, err
	}
	return binding == record.SessionReleaseSHA256, nil
}

// AssessTaskRetirementContext decides eligibility passively: it creates no
// lock, memo, record or directory, and takes only existing task exclusions.
// The guard supplies external facts while those exclusions are held.
func (s *Store) AssessTaskRetirementContext(ctx context.Context, id string, cutoff time.Time, guard RetirementGuard) (_ retention.Decision, resultErr error) {
	if err := task.ValidateTaskID(id); err != nil {
		return retention.Decision{}, err
	}
	if guard == nil || ctx == nil {
		return retention.Decision{}, task.ErrInvalidPermit
	}
	if err := s.maintLock.LockSHNonblockingContext(ctx); err != nil {
		return retention.Decision{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, s.maintLock.Unlock()) }()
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
	if closure, pending := retirementPendingClosure(err); pending {
		return retention.Decide(retention.Facts{Closure: closure}, cutoff), nil
	}
	return decision, err
}

// retirementPendingClosure maps a busy or absent task exclusion to a refusal.
// Cleanup faults and every other error stay errors.
func retirementPendingClosure(err error) (retention.Closure, bool) {
	if err == nil || CleanupFault(err) {
		return retention.ClosureUnknown, false
	}
	busy := func(cause error) bool { return errors.Is(cause, task.ErrLockBusy) }
	var pending *connectorClosurePendingError
	if errors.As(err, &pending) && task.AllErrorCauses(err, func(cause error) bool { return busy(cause) || errors.Is(cause, os.ErrNotExist) }) {
		if pending.reason == ConnectorClosureOwnerBusy {
			return retention.ClosureOwnerBusy, true
		}
		return retention.ClosureUnproven, true
	}
	if task.AllErrorCauses(err, busy) {
		return retention.ClosureOwnerBusy, true
	}
	return retention.ClosureUnknown, false
}

// retirementCandidate is every proven value the retirement record binds.
type retirementCandidate struct {
	requestSHA256   string
	metaSHA256      string
	closure         retirementClosure
	publication     task.TaskRetirementPublication
	outcomeEvidence string
	sessionRelease  string
}

type retirementClosure struct {
	kind            ConnectorClosureKind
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
	facts.NamespaceRefusal = observed(refusal != nil)
	if refusal != nil {
		return facts, nil, nil
	}
	closure, err := td.retirementClosureOwnedContext(ctx)
	if err != nil || closure == nil {
		return facts, nil, err
	}
	facts.Closure, facts.ClosedAt = retention.ClosureExecuted, closure.closedAt
	if closure.kind == ConnectorClosureNeverStarted {
		facts.Closure = retention.ClosureNeverStarted
	}
	request, meta, specHash, metaHash, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return facts, nil, err
	}
	candidate := &retirementCandidate{requestSHA256: specHash, metaSHA256: metaHash, closure: *closure}
	publication, sealClosedAt, err := td.retirementPublicationOwnedContext(ctx, meta, specHash, metaHash, closure.kind == ConnectorClosureNeverStarted, candidate)
	if err != nil {
		return facts, nil, err
	}
	facts.Publication = publication
	if sealClosedAt.After(facts.ClosedAt) {
		facts.ClosedAt = sealClosedAt
	}
	candidate.closure.closedAt = facts.ClosedAt
	if err = td.retirementBindingFactsContext(ctx, request, &facts); err != nil {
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

func observed(present bool) retention.Observation {
	if present {
		return retention.ObservationPresent
	}
	return retention.ObservationAbsent
}

func (td *TaskDir) retirementBindingFactsContext(ctx context.Context, request *task.TaskRecord, facts *retention.Facts) error {
	_, managedBytes, err := remotedata.Classify(request.CanonicalCwd)
	if err != nil {
		return err
	}
	facts.GatewayOrigin = observed(request.Origin != nil)
	facts.RemoteDependency = observed(request.Remote != nil || managedBytes)
	facts.WorkspaceBinding = observed(request.Workspace != nil)
	return nil
}

// retirementClosureOwnedContext reuses the owned closure proof, then reads the
// referenced canonical record for the closure time. It never records a memo.
func (td *TaskDir) retirementClosureOwnedContext(ctx context.Context) (*retirementClosure, error) {
	proof, err := td.proveConnectorClosureOwnedContext(ctx, nil)
	if err != nil || proof == nil {
		return nil, err
	}
	if proof.Kind == ConnectorClosureNeverStarted {
		return td.neverStartedRetirementClosureContext(ctx, proof)
	}
	evidence, err := LoadLifetimeEvidenceContext(ctx, td)
	if err != nil {
		return nil, err
	}
	lifetime, err := task.ResolveLifetimeClosure(evidence)
	if err != nil {
		return nil, err
	}
	candidate, err := nativeConnectorClosureCandidate(lifetime, evidence)
	if err != nil {
		return nil, err
	}
	data, err := td.store.readBytesContext(ctx, filepath.Join(td.Dir, candidate.reference), task.MaxControlRecordSize)
	if err != nil {
		return nil, err
	}
	if candidate.kind != proof.Kind || task.ComputeSHA256(data) != proof.ReferenceSHA256 {
		return nil, fmt.Errorf("%w: closure reference changed under task exclusions", task.ErrEvidenceFault)
	}
	closedAt, err := latestTimestamp(lifetimeClosureTimes(evidence)...)
	if err != nil {
		return nil, err
	}
	return &retirementClosure{kind: proof.Kind, reference: candidate.reference, referenceSHA256: proof.ReferenceSHA256, closedAt: closedAt}, nil
}

func lifetimeClosureTimes(evidence task.LifetimeEvidence) []string {
	var times []string
	if evidence.WorkerWait != nil {
		times = append(times, evidence.WorkerWait.ObservedAt)
	}
	if evidence.Termination != nil {
		times = append(times, evidence.Termination.ObservedAt)
	}
	return times
}

func (td *TaskDir) neverStartedRetirementClosureContext(ctx context.Context, proof *ConnectorExecutionClosure) (*retirementClosure, error) {
	name, digest, err := td.permanentLaunchRefusalContext(ctx)
	if err != nil {
		return nil, err
	}
	if name == "outcome.json" || digest != proof.ReferenceSHA256 {
		return nil, fmt.Errorf("%w: launch refusal changed under task exclusions", task.ErrEvidenceFault)
	}
	refusal, err := td.ReadStopRequest(strings.TrimSuffix(filepath.Base(name), stopRequestSuffix))
	if err != nil {
		return nil, err
	}
	requestedAt, err := latestTimestamp(refusal.RequestedAt)
	if err != nil {
		return nil, err
	}
	return &retirementClosure{kind: proof.Kind, reference: name, referenceSHA256: digest, closedAt: requestedAt}, ctx.Err()
}

func latestTimestamp(values ...string) (time.Time, error) {
	var latest time.Time
	for _, value := range values {
		parsed, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return time.Time{}, fmt.Errorf("%w: closure timestamp: %w", task.ErrEvidenceFault, err)
		}
		if parsed.After(latest) {
			latest = parsed
		}
	}
	if latest.IsZero() {
		return time.Time{}, fmt.Errorf("%w: closure has no timestamp", task.ErrEvidenceFault)
	}
	return latest, nil
}

// retirementPublicationOwnedContext classifies publication with the canonical
// outcome and seal readers. Malformed or contradictory evidence is Invalid;
// only an interruption remains an error.
func (td *TaskDir) retirementPublicationOwnedContext(ctx context.Context, meta *task.MetaRecord, specHash, metaHash string, neverStarted bool, candidate *retirementCandidate) (retention.Publication, time.Time, error) {
	outcome, err := td.readWinnerContext(ctx, meta, specHash, metaHash)
	if observationInterrupted(err) {
		return retention.PublicationUnknown, time.Time{}, err
	}
	if err == nil {
		return td.publishedRetirementContext(ctx, meta, specHash, metaHash, outcome, candidate)
	}
	if !errors.Is(err, errNoOutcome) {
		return retention.PublicationInvalid, time.Time{}, nil
	}
	_, err = td.readSealContext(ctx, meta.Predicate, specHash, metaHash)
	if observationInterrupted(err) {
		return retention.PublicationUnknown, time.Time{}, err
	}
	if err == nil {
		return retention.PublicationSealedUnpublished, time.Time{}, nil
	}
	if !errors.Is(err, task.ErrNoSeal) {
		return retention.PublicationInvalid, time.Time{}, nil
	}
	unselected, err := td.taskRecordsAbsentContext(ctx, "result.txt", "publish.reject")
	if err != nil {
		return retention.PublicationUnknown, time.Time{}, err
	}
	if !unselected {
		return retention.PublicationInvalid, time.Time{}, nil
	}
	if neverStarted {
		candidate.publication = task.TaskRetirementNeverStarted
		return retention.PublicationNeverStarted, time.Time{}, nil
	}
	candidate.publication = task.TaskRetirementUnpublished
	return retention.PublicationClosedUnsealed, time.Time{}, nil
}

func (td *TaskDir) publishedRetirementContext(ctx context.Context, meta *task.MetaRecord, specHash, metaHash string, outcome *task.OutcomeRecord, candidate *retirementCandidate) (retention.Publication, time.Time, error) {
	publication, verdict := retention.PublicationCommitted, task.TaskRetirementCommitted
	switch outcome.Verdict {
	case task.VerdictCommitted:
	case task.VerdictRejected:
		publication, verdict = retention.PublicationRejected, task.TaskRetirementRejected
	default:
		return retention.PublicationInvalid, time.Time{}, nil
	}
	// The winner reader already validated the sealed manifest; the seal is
	// read again only for its closure time.
	seal, err := td.readSealMetadata(meta.Predicate, specHash, metaHash, func(path string, dst any) error { return td.store.readRecordContext(ctx, path, dst) })
	if err != nil {
		return invalidRetirementPublication(err)
	}
	closedAt, err := latestTimestamp(seal.ClosedAt)
	if err != nil {
		return invalidRetirementPublication(err)
	}
	candidate.publication, candidate.outcomeEvidence = verdict, outcome.EvidenceSHA256
	return publication, closedAt, nil
}

// invalidRetirementPublication refuses retirement for unusable publication
// evidence; only an interrupted observation is returned as an error.
func invalidRetirementPublication(err error) (retention.Publication, time.Time, error) {
	if observationInterrupted(err) {
		return retention.PublicationUnknown, time.Time{}, err
	}
	return retention.PublicationInvalid, time.Time{}, nil
}

// retirementSession is the held session lease of a retiring claimant.
type retirementSession struct {
	dir  string
	lock *LockFile
}

func taskSessionDirectory(td *TaskDir, request *task.TaskRecord) string {
	return td.sessionDirectory(request.Provider, request.PriorSession.ConversationID)
}

// retirementSessionOwnedContext classifies the task's own continuation claim.
// A release counts only when its recorded digest is a valid terminal proof
// under the existing accepted-proof families; the run lease is already held.
func (td *TaskDir) retirementSessionOwnedContext(ctx context.Context, request *task.TaskRecord, retiring bool, held *retirementSession, candidate *retirementCandidate) (retention.Session, error) {
	if request.PriorSession == nil {
		return retention.SessionNone, nil
	}
	provider, conversation := request.Provider, request.PriorSession.ConversationID
	dir := taskSessionDirectory(td, request)
	claim, err := td.readClaim(dir, td.TaskID, provider, conversation)
	if task.RecordAbsent(err) {
		return retention.SessionNone, nil
	}
	if err != nil {
		return retention.SessionUnknown, err
	}
	session, release, err := td.retirementReleaseContext(ctx, dir, claim)
	if err != nil || session != retention.SessionReleased {
		return session, err
	}
	if retiring && (held == nil || held.dir != dir) {
		// Retirement validates a release only under that session's lease.
		return retention.SessionUnknown, nil
	}
	binding, err := task.TaskRetirementSessionReleaseSHA256(task.TaskRetirementSessionBinding{Provider: provider, ConversationID: conversation, EvidenceSHA256: release.PredecessorEvidenceSHA256})
	if err != nil {
		mismatch, _, mismatchErr := mismatchedRetirementRelease(err)
		return mismatch, mismatchErr
	}
	candidate.sessionRelease = binding
	return retention.SessionReleased, nil
}

// retirementReleaseContext classifies the recorded release of claim. A release
// that is invalid, foreign to the claim or not backed by an accepted terminal
// proof is a mismatch; only an interrupted observation is an error.
func (td *TaskDir) retirementReleaseContext(ctx context.Context, dir string, claim *task.SessionClaimRecord) (retention.Session, *task.SessionReleaseRecord, error) {
	var release task.SessionReleaseRecord
	err := td.store.readRecordContext(ctx, filepath.Join(dir, claim.TaskID+".release.json"), &release)
	if task.RecordAbsent(err) {
		return retention.SessionReleasePending, nil, nil
	}
	if err != nil {
		return retention.SessionUnknown, nil, err
	}
	matches := release.TaskID == claim.TaskID && release.RootID == claim.RootID && release.Provider == claim.Provider && release.ConversationID == claim.ConversationID
	if err = task.ValidateSessionReleaseRecord(&release); err == nil && !matches {
		err = task.ErrIdentityMismatch
	}
	if err == nil {
		_, err = td.sessionProofRecordContext(ctx, release.PredecessorEvidenceSHA256)
	}
	if err != nil {
		return mismatchedRetirementRelease(err)
	}
	return retention.SessionReleased, &release, nil
}

// mismatchedRetirementRelease refuses retirement for an unusable release;
// only an interrupted observation is returned as an error.
func mismatchedRetirementRelease(err error) (retention.Session, *task.SessionReleaseRecord, error) {
	if observationInterrupted(err) {
		return retention.SessionUnknown, nil, err
	}
	return retention.SessionReleaseMismatch, nil, nil
}

func lockBusyOnly(err error) bool {
	return err != nil && !CleanupFault(err) && task.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, task.ErrLockBusy) })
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
	if err := task.ValidateTaskID(id); err != nil {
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
	if err = s.maintLock.LockSHNonblockingContext(ctx); err != nil {
		return retirementBusy(result, cutoff, err)
	}
	defer func() { resultErr = errors.Join(resultErr, s.maintLock.Unlock()) }()
	record, err := s.ReadTaskRetirementContext(ctx, id)
	if err != nil {
		return result, err
	}
	if record != nil {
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
	return s.retireUnderNamespaceContext(ctx, td, session, cutoff, guard)
}

func retirementBusy(result RetirementResult, cutoff time.Time, err error) (RetirementResult, error) {
	if lockBusyOnly(err) {
		result.Decision = retention.Decide(retention.Facts{Closure: retention.ClosureOwnerBusy}, cutoff)
		return result, nil
	}
	return result, err
}

// openRetirementCandidateContext opens an existing task and reads its request
// only to locate a session claim; eligibility is proven later under locks.
func (s *Store) openRetirementCandidateContext(ctx context.Context, id string) (*TaskDir, *task.TaskRecord, error) {
	td, err := s.newTaskHandle(id, false)
	if err != nil {
		if task.RecordAbsent(err) {
			trashed, trashErr := s.entryExists(s.retentionPath(retentionTrashName, id))
			if trashErr == nil && trashed {
				return nil, nil, fmt.Errorf("%w: retired directory without retirement record", ErrTaskRetirementConflict)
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
func (s *Store) acquireRetirementSessionContext(ctx context.Context, td *TaskDir, request *task.TaskRecord) (*retirementSession, error) {
	if request == nil || request.PriorSession == nil {
		return nil, nil
	}
	dir := taskSessionDirectory(td, request)
	present, err := s.entryExists(filepath.Join(dir, td.TaskID+".claim.json"))
	if task.RecordAbsent(err) || (err == nil && !present) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	lock, err := s.openExistingLock(filepath.Join(dir, ".session.lock"), LockLevelSession)
	if err != nil {
		return nil, err
	}
	if err = lock.LockEXNonblockingContext(ctx); err != nil {
		return nil, errors.Join(err, lock.Close())
	}
	return &retirementSession{dir: dir, lock: lock}, nil
}

// retireUnderNamespaceContext takes the namespace leases, rechecks the
// retirement record under the per-ID lease, and retires under the task
// exclusions.
func (s *Store) retireUnderNamespaceContext(ctx context.Context, td *TaskDir, session *retirementSession, cutoff time.Time, guard RetirementGuard) (result RetirementResult, resultErr error) {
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
		return s.resumeRetirementOwnedContext(ctx, record, cutoff)
	}
	err = td.withTaskObservationExclusionContext(ctx, false, false, func() error {
		facts, candidate, gatherErr := td.retirementFactsOwnedContext(ctx, true, session, guard)
		if gatherErr != nil {
			return gatherErr
		}
		result.Decision = retention.Decide(facts, cutoff)
		if !result.Decision.Eligible {
			return nil
		}
		return s.commitRetirementOwnedContext(ctx, td, candidate, session)
	})
	if closure, pending := retirementPendingClosure(err); pending {
		result.Decision = retention.Decide(retention.Facts{Closure: closure}, cutoff)
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.Retired, result.CleanupPending = result.Decision.Eligible, result.Decision.Eligible
	return result, nil
}

// commitRetirementOwnedContext runs under every retirement exclusion. A
// released claim's session directory is made durable first, because the
// retained proof is deleted with the task; then the record is committed and
// the directory leaves the task namespace.
func (s *Store) commitRetirementOwnedContext(ctx context.Context, td *TaskDir, candidate *retirementCandidate, session *retirementSession) error {
	if candidate == nil || candidate.publication == "" {
		return fmt.Errorf("%w: eligible retirement without a complete candidate", task.ErrInvariantFault)
	}
	if candidate.sessionRelease != "" {
		if session == nil {
			return fmt.Errorf("%w: released claim without its session lease", task.ErrInvariantFault)
		}
		if err := s.retirementBarrier(session.dir); err != nil {
			return err
		}
	}
	source, err := s.retirementSourceContext(ctx, td.TaskID)
	if err != nil {
		return err
	}
	record := task.TaskRetirementRecord{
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
		RetiredAt:              timestamp(),
	}
	if err = s.validateTaskRetirement(&record, td.TaskID); err != nil {
		return err
	}
	data, err := marshalControlRecord(record)
	if err != nil {
		return err
	}
	if len(data) > task.MaxTaskRetirementRecordSize {
		return task.ErrControlRecordTooBig
	}
	directory := s.retentionPath(retentionIDsName)
	if err = s.mkdirContext(ctx, directory, s.faultInjector); err != nil {
		return err
	}
	if err = s.commitConnectorRecordContext(ctx, directory, td.TaskID+".json", data); err != nil {
		return err
	}
	return s.moveRetiredTaskOwnedContext(ctx, td.TaskID, record.Source)
}

func (s *Store) retirementSourceContext(ctx context.Context, id string) (task.TaskRetirementSource, error) {
	tasks, err := s.openDir(filepath.Join(s.Root, "tasks"))
	if err != nil {
		return task.TaskRetirementSource{}, err
	}
	defer closeFileQuietly(tasks)
	var parent, child unix.Stat_t
	if err = unix.Fstat(int(tasks.Fd()), &parent); err != nil {
		return task.TaskRetirementSource{}, err
	}
	if err = unix.Fstatat(int(tasks.Fd()), id, &child, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return task.TaskRetirementSource{}, err
	}
	if CheckPrivateStat(&child, os.Geteuid(), true) != PrivateStatAccepted || child.Dev != parent.Dev {
		return task.TaskRetirementSource{}, fmt.Errorf("%w: task directory is not a private directory on the state root filesystem", task.ErrEvidenceFault)
	}
	return task.TaskRetirementSource{Inode: uint64(child.Ino), ParentInode: uint64(parent.Ino)}, ctx.Err()
}

// directoryIdentityMatches compares the recorded inode with a directory
// observed below parent. Device numbers are compared only with the parent
// observed now, never with a recorded device: a rename keeps the filesystem,
// and an unchanged volume may get a new device number after a restart.
func directoryIdentityMatches(stat, parent *unix.Stat_t, inode uint64) bool {
	return stat.Mode&unix.S_IFMT == unix.S_IFDIR && stat.Dev == parent.Dev && uint64(stat.Ino) == inode
}

// moveRetiredTaskOwnedContext renames the exact recorded task directory into
// trash. The caller holds the per-ID namespace lease, so only this owner
// creates or removes the trash entry. Both parents are barriered afterward.
func (s *Store) moveRetiredTaskOwnedContext(ctx context.Context, id string, source task.TaskRetirementSource) (resultErr error) {
	trashPath := s.retentionPath(retentionTrashName)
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
	var parent, child, target, trashStat unix.Stat_t
	if err = unix.Fstat(int(tasks.Fd()), &parent); err != nil {
		return err
	}
	if err = unix.Fstat(int(trash.Fd()), &trashStat); err != nil {
		return err
	}
	if err = unix.Fstatat(int(tasks.Fd()), id, &child, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if uint64(parent.Ino) != source.ParentInode || trashStat.Dev != parent.Dev || !directoryIdentityMatches(&child, &parent, source.Inode) {
		return fmt.Errorf("%w: task directory identity changed", ErrTaskRetirementConflict)
	}
	err = unix.Fstatat(int(trash.Fd()), id, &target, unix.AT_SYMLINK_NOFOLLOW)
	if err == nil {
		return fmt.Errorf("%w: retention trash entry already exists", ErrTaskRetirementConflict)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = s.retirementHook(func(injector RetirementInjector) error {
		return injector.OnRetirementRename(filepath.Join(tasksPath, id), filepath.Join(trashPath, id))
	}); err != nil {
		return err
	}
	if err = unix.Renameat(int(tasks.Fd()), id, int(trash.Fd()), id); err != nil {
		return err
	}
	return s.barrierRetirementParents()
}

func (s *Store) barrierRetirementParents() error {
	for _, directory := range []string{filepath.Join(s.Root, "tasks"), s.retentionPath(retentionTrashName)} {
		if err := s.retirementBarrier(directory); err != nil {
			return fmt.Errorf("%w: task retirement: %w", task.ErrUncertainDurability, err)
		}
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
func (s *Store) resumeRetirementContext(ctx context.Context, record *task.TaskRetirementRecord, cutoff time.Time) (result RetirementResult, resultErr error) {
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
func (s *Store) resumeRetirementOwnedContext(ctx context.Context, record *task.TaskRetirementRecord, cutoff time.Time) (RetirementResult, error) {
	result := RetirementResult{TaskID: record.TaskID, Decision: retention.Eligible(), Retired: true}
	if err := s.retirementBarrier(s.retentionPath(retentionIDsName)); err != nil {
		return result, fmt.Errorf("%w: task retirement record: %w", task.ErrUncertainDurability, err)
	}
	source, err := s.entryExists(filepath.Join(s.Root, "tasks", record.TaskID))
	if err != nil && !task.RecordAbsent(err) {
		return result, err
	}
	trashed, err := s.entryExists(s.retentionPath(retentionTrashName, record.TaskID))
	if err != nil && !task.RecordAbsent(err) {
		return result, err
	}
	switch {
	case source && trashed:
		return result, fmt.Errorf("%w: task directory and retired directory both exist", ErrTaskRetirementConflict)
	case !source:
		result.CleanupPending = trashed
		if trashed {
			return result, s.barrierRetirementParents()
		}
		return result, nil
	}
	observed, err := s.retirementSourceContext(ctx, record.TaskID)
	if err != nil {
		return result, err
	}
	if observed != record.Source {
		return result, fmt.Errorf("%w: task directory identity changed", ErrTaskRetirementConflict)
	}
	td, err := s.newTaskHandle(record.TaskID, false)
	if err != nil {
		return result, err
	}
	err = td.withTaskObservationExclusionContext(ctx, false, false, func() error {
		return s.moveRetiredTaskOwnedContext(ctx, record.TaskID, record.Source)
	})
	err = errors.Join(err, td.Close())
	if closure, pending := retirementPendingClosure(err); pending {
		result.Decision = retention.Decide(retention.Facts{Closure: closure}, cutoff)
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.Resumed, result.CleanupPending = true, true
	return result, nil
}

// ReclaimRetiredTasksContext removes retired directories from retention
// trash, visiting at most limit entries whose names sort after after, in name
// order, and stopping early once budget has elapsed after the first entry. Each entry is removed only under its per-ID namespace lease, with a
// valid retirement record whose recorded identity matches the entry. Anything
// else is preserved and reported. Passing the result's Last as after continues
// the scan; it is resumable after any interruption.
func (s *Store) ReclaimRetiredTasksContext(ctx context.Context, after string, limit int, budget time.Duration) (result ReclaimResult, resultErr error) {
	if ctx == nil {
		return result, task.ErrInvalidPermit
	}
	if limit < 1 || budget <= 0 {
		return result, fmt.Errorf("%w: reclaim limit and budget must be positive", task.ErrInvariantFault)
	}
	ancestors, err := s.beginConnectorMutationContext(ctx, false)
	if err != nil {
		return result, err
	}
	defer s.finishConnectorAncestors(&resultErr, ancestors)
	names, err := s.retentionTrashNames()
	if err != nil {
		return result, err
	}
	start, visited := slices.BinarySearch(names, after)
	if visited {
		start++
	}
	names = names[start:]
	if len(names) > limit {
		names, result.More = names[:limit], true
	}
	started := time.Now()
	for i, name := range names {
		if err = ctx.Err(); err != nil {
			return result, err
		}
		// The budget is a target: the pass always visits one entry, then
		// stops at the first boundary past it and resumes after Last.
		if i > 0 && time.Since(started) >= budget {
			result.More = true
			break
		}
		result.Last = name
		reason, reclaimErr := s.reclaimRetiredTaskContext(ctx, name)
		if reclaimErr != nil {
			return result, reclaimErr
		}
		if reason != "" {
			result.Pending = append(result.Pending, ReclaimPending{Name: name, Reason: reason})
			continue
		}
		result.Reclaimed = append(result.Reclaimed, name)
	}
	return result, nil
}

func (s *Store) retentionTrashNames() ([]string, error) {
	trash, err := s.openDir(s.retentionPath(retentionTrashName))
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names, err := trash.Readdirnames(-1)
	if err = errors.Join(err, trash.Close()); err != nil {
		return nil, err
	}
	slices.Sort(names)
	return names, nil
}

func (s *Store) reclaimRetiredTaskContext(ctx context.Context, name string) (reason string, resultErr error) {
	if task.ValidateTaskID(name) != nil {
		return ReclaimPendingUnrecognized, nil
	}
	namespace, err := s.taskNamespaceContext(ctx, name)
	if lockBusyOnly(err) {
		return ReclaimPendingBusy, nil
	}
	if err != nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, s.closeNamespace(namespace)) }()
	record, err := s.ReadTaskRetirementContext(ctx, name)
	if observationInterrupted(err) {
		return "", err
	}
	if err != nil {
		return ReclaimPendingRecordUnreadable, nil
	}
	if record == nil {
		return ReclaimPendingRecordMissing, nil
	}
	trashPath := s.retentionPath(retentionTrashName)
	trash, err := s.openDir(trashPath)
	if err != nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, trash.Close()) }()
	var entry, parent unix.Stat_t
	if err = unix.Fstat(int(trash.Fd()), &parent); err != nil {
		return "", err
	}
	err = unix.Fstatat(int(trash.Fd()), name, &entry, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, os.ErrNotExist) {
		return "", s.retirementBarrier(trashPath)
	}
	if err != nil {
		return "", err
	}
	if !directoryIdentityMatches(&entry, &parent, record.Source.Inode) || CheckPrivateStat(&entry, os.Geteuid(), true) != PrivateStatAccepted {
		return ReclaimPendingIdentityMismatch, nil
	}
	if err = s.retirementHook(func(injector RetirementInjector) error {
		return injector.OnRetirementReclaim(filepath.Join(trashPath, name))
	}); err != nil {
		return "", err
	}
	if err = s.removeTrashEntry(trash, name); err != nil {
		return "", err
	}
	return "", s.retirementBarrier(trashPath)
}

// removeTrashEntry removes name below the validated trash directory through an
// os.Root that must identify that same directory.
func (s *Store) removeTrashEntry(trash *os.File, name string) (resultErr error) {
	root, err := s.rootHandle.OpenRoot(filepath.Join(retentionDirectoryName, retentionTrashName))
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, root.Close()) }()
	opened, err := root.Stat(".")
	if err != nil {
		return err
	}
	held, err := trash.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(opened, held) {
		return fmt.Errorf("%w: retention trash was replaced", ErrTaskRetirementConflict)
	}
	return root.RemoveAll(name)
}
