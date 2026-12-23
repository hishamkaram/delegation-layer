package prunecommand

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/prunepolicy"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/storeaccess"
	"github.com/hishamkaram/delegation-layer/internal/app/storecustody"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	taskprune "github.com/hishamkaram/delegation-layer/internal/app/prune"

	"github.com/hishamkaram/delegation-layer/internal/app/prunefacts"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/retention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
)

// A retirement batch holds the root bootstrap lease for at most this many
// tasks or about this long, then releases it so admissions can proceed. The
// duration is a target checked between tasks, not a guarantee.
const (
	pruneBatchTasks    = 32
	pruneBatchDuration = 2 * time.Second
	// pruneFaultLimit bounds the per-task faults listed in one response.
	pruneFaultLimit = 20
)

const (
	pruneModePreview = "preview"
	pruneModeApply   = "apply"
)

// A blocked apply stopped before further mutation; rerunning resumes it.
const (
	// pruneBlockedTransition: a private supervisor migration, bootstrap,
	// upgrade, runtime restart or identity publication is unfinished.
	pruneBlockedTransition = "runtime_transition_pending"
	// pruneBlockedNoBootstrap: the run requires the root bootstrap lease and
	// the root has none.
	pruneBlockedNoBootstrap = "bootstrap_lock_unavailable"
)

// pruneRun is one invocation's mutable progress. Only the command goroutine
// writes it; the response is derived once at the end.
type pruneRun struct {
	store  *taskdir.Store
	cutoff time.Time
	tally  retention.Tally
	faults []taskprune.Fault
	// Only the public list is truncated. Keep independent causes, including
	// cleanup owners, until the entire run's proof status is known.
	causes        []error
	interrupted   bool
	cleanupFailed bool
	// automatic and blocked: see Automatic and the
	// pruneBlocked reasons. blocked is set once and stops all mutation.
	automatic  *automaticApply
	release    func() error
	blocked    string
	schedule   prunefacts.Schedule
	queueState string
	cleanup    map[string]int
	// retirementUncertain records that a retirement in this run returned
	// prooferr.ErrUncertainDurability. Its rename may not be durable, so this
	// run reclaims nothing; a later apply proves the retirement again first.
	retirementUncertain bool
}

// Run executes a manual preview or apply.
func (env Environment) Run(ctx context.Context, root string, age time.Duration, apply bool, registry func() predicate.Registry) (controlresponse.Envelope, int, error) {
	return env.run(ctx, root, age, apply, nil, registry)
}

type automaticApply struct {
	pinHost     func(context.Context) (taskdir.RootPin, error)
	beforeApply func(context.Context) error
}

// Automatic requires the live host's physical root, a checkpoint from the
// scheduler and a bootstrap lease. It never falls back to manual apply.
func (env Environment) Automatic(root string, pinHost func(context.Context) (taskdir.RootPin, error), age time.Duration, registry func() predicate.Registry) func(context.Context, func(context.Context) error) (controlresponse.Envelope, int, error) {
	return func(ctx context.Context, beforeApply func(context.Context) error) (controlresponse.Envelope, int, error) {
		return env.run(ctx, root, age, true, &automaticApply{pinHost: pinHost, beforeApply: beforeApply}, registry)
	}
}

func (env Environment) run(ctx context.Context, rootPath string, age time.Duration, apply bool, automatic *automaticApply, resolveRegistry func() predicate.Registry) (result controlresponse.Envelope, code int, resultErr error) {
	response := controlresponse.New("tasks")
	mode := pruneModePreview
	if apply {
		mode = pruneModeApply
	}
	cutoff := env.now().UTC().Add(-age)
	report := &taskprune.Response{Action: "prune", Mode: mode, Cutoff: cutoff.Format(time.RFC3339Nano), Refusals: map[string]int{}}
	response.TaskPrune = report
	root, err := taskstatepath.ResolveRoot(rootPath)
	if err != nil {
		commandfailure.Set(&response, err)
		return response, 1, err
	}
	registry := resolveRegistry()
	run := &pruneRun{cutoff: cutoff, tally: retention.NewTally(), cleanup: map[string]int{}, automatic: automatic}
	// The probe needs maintenance SH and writes scratch data. Neither is
	// appropriate for previews, foreign roots or losing contenders.
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, root, registry)
	if err != nil {
		if prunefacts.Interrupted(ctx, err) {
			return run.finish(ctx, response, err)
		}
		cause := pruneRootError(err)
		commandfailure.Set(&response, cause)
		return response, 1, cause
	}
	mergeClose := func(resource string, closeErr error) {
		if closeErr != nil {
			resultErr = pruneCleanupFailure(&result, resource, resultErr, closeErr)
			code = 1
		}
	}
	defer func() {
		if !storecustody.Retained(resultErr, store) {
			mergeClose("task_store", store.Close())
		}
		if run.release != nil {
			mergeClose("retention_lock", run.release())
		}
	}()
	response.RootID, run.store = store.RootID, store
	if apply {
		err = run.prepareApply(ctx)
		if err != nil || run.stopped() {
			return run.finish(ctx, response, err)
		}
	}
	schedule, closeSchedule, err := prunefacts.OpenSchedule(ctx, root, registry)
	if err != nil {
		return run.finish(ctx, response, err)
	}
	run.schedule = schedule
	defer func() { mergeClose("schedule_store", closeSchedule()) }()
	ids, err := store.TaskIDs(ctx)
	if err != nil {
		return run.finish(ctx, response, err)
	}
	if apply {
		err = run.apply(ctx, ids, env)
	} else {
		err = run.preview(ctx, ids, env)
	}
	return run.finish(ctx, response, err)
}

// A cleanup fault invalidates previously retryable contention. Keep its
// cause without publishing conflicting retry guidance.
func pruneCleanupFailure(result *controlresponse.Envelope, resource string, prior, closeErr error) error {
	failure := &controlfact.ControlFactError{ResourceKind: "root", ResourceID: result.RootID, FactKind: "retention_cleanup", Name: resource, ReasonCode: "retention_cleanup_failed", NextAction: prunepolicy.NextReport, Cause: closeErr}
	if fact := result.ControlFact; fact != nil && fact.NextAction == prunepolicy.NextRerun {
		failure.Cause = prooferr.JoinOutcome(prior, closeErr)
		prior = nil
	}
	report := result.TaskPrune
	report.Complete, report.ReasonCode, report.NextAction = false, "", prunepolicy.NextReport
	return commandfailure.Close(result, prior, failure)
}

// Keep the lease through the probe, checkpoint and final store cleanup.
func (r *pruneRun) prepareApply(ctx context.Context) error {
	if r.automatic != nil {
		if err := r.automatic.checkRoot(ctx, r.store); err != nil {
			return err
		}
	}
	var err error
	r.release, err = r.store.TryAcquireRetentionContext(ctx)
	switch {
	case err == nil:
		return r.prepareWinner(ctx)
	case prunefacts.Interrupted(ctx, err):
		return err
	case prunepolicy.BusyOnly(err):
		r.blocked = taskprune.RetentionBusy
		return nil
	default:
		return &controlfact.ControlFactError{ResourceKind: "root", ResourceID: r.store.RootID, FactKind: "retention_lease", Name: "task-retention", ReasonCode: "retention_lock_failed", NextAction: prunepolicy.NextReport, Cause: err}
	}
}

func (a *automaticApply) checkRoot(ctx context.Context, store *taskdir.Store) error {
	var pin taskdir.RootPin
	var err error = taskfault.ErrIdentityMismatch
	if a.pinHost != nil {
		pin, err = a.pinHost(ctx)
		if err == nil {
			err = storeaccess.Check(ctx, store, &pin)
		}
	}
	if err == nil || prunefacts.Interrupted(ctx, err) {
		return err
	}
	reason := "retention_root_unavailable"
	if prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch) {
		reason = "retention_root_mismatch"
	}
	return &controlfact.ControlFactError{ResourceKind: "root", ResourceID: store.RootID, FactKind: "retention_root", Name: "root.json", ReasonCode: reason, NextAction: prunepolicy.NextReport, Cause: err}
}

func (r *pruneRun) prepareWinner(ctx context.Context) error {
	if err := r.store.ProbeFilesystemSupportContext(ctx); err != nil {
		// The maintenance wait precedes all scratch work. A probe failure
		// or any joined release fault must still stop the run.
		if filelease.InterruptedWait(ctx, err) {
			return ctx.Err()
		}
		return fmt.Errorf("filesystem support check failed: %w", err)
	}
	if r.automatic == nil || r.stopForInterruption(ctx) {
		return nil
	}
	if r.automatic.beforeApply == nil {
		return task.ErrInvalidPermit
	}
	if err := r.automatic.beforeApply(ctx); err != nil {
		return err
	}
	return ctx.Err()
}

func pruneRootError(err error) error {
	if task.RecordAbsent(err) {
		return &controlfact.ControlFactError{ResourceKind: "root", FactKind: "state_root", Name: "root.json", ReasonCode: "state_root_not_initialized", NextAction: "check_root", Cause: err}
	}
	return err
}

// noteQueue records the observation of a snapshot that examined tasks. The
// report keeps the weakest: observed only if every such snapshot was.
func (r *pruneRun) noteQueue(queue prunefacts.Queue) {
	if state := queue.State(); r.queueState == "" || state != prunefacts.Observed {
		r.queueState = state
	}
}

// preview assesses every task passively against one queue snapshot. Closed
// tasks gain no queue row, so an older snapshot can only over-refuse.
func (r *pruneRun) preview(ctx context.Context, ids []string, env Environment) error {
	queue, err := r.observeQueue(ctx, env)
	if err != nil {
		return err
	}
	r.noteQueue(queue)
	guard := prunefacts.NewGuard(r.store, queue, r.schedule)
	for _, id := range ids {
		if r.stopForInterruption(ctx) {
			return nil
		}
		decision, assessErr := r.store.AssessTaskRetirementContext(ctx, id, r.cutoff, guard)
		if stop, recordErr := r.recordAssessment(ctx, id, decision, assessErr); stop || recordErr != nil {
			return recordErr
		}
		if decision.Eligible && assessErr == nil {
			size, sizeErr := r.store.TaskLogicalBytesContext(ctx, id)
			if sizeErr != nil {
				r.sizeFault(ctx, id, sizeErr)
				if r.interrupted {
					return nil
				}
				continue
			}
			r.tally.LogicalCandidates += size
		}
	}
	pending, err := r.store.PendingRetirementReclamationContext(ctx)
	r.tally.CleanupPending += pending
	return err
}

// observeQueue takes the root bootstrap lease only for one snapshot. A root
// without a published bootstrap lock has no observable private queue.
func (r *pruneRun) observeQueue(ctx context.Context, env Environment) (prunefacts.Queue, error) {
	var queue prunefacts.Queue
	err := r.withBootstrap(ctx, env, func(locked context.Context, entered bool) error {
		if !entered {
			return nil
		}
		var observeErr error
		queue, observeErr = env.observeQueue(locked, r.store)
		return observeErr
	})
	return queue, err
}

// withBootstrap runs action under the existing bootstrap EX lease, or without
// it when the root has none, reporting which.
func (r *pruneRun) withBootstrap(ctx context.Context, env Environment, action func(context.Context, bool) error) error {
	entered := false
	err := env.bootstrap(ctx, r.store.Root, func(locked context.Context) error {
		entered = true
		return action(locked, true)
	})
	if !entered && (prooferr.DecisionIs(err, pueue.ErrPrivateSupervisorNotInitialized) || task.RecordAbsent(err)) {
		return action(ctx, false)
	}
	return err
}

// classifyInterruption is the run's one interruption rule: a pure
// interruption of this invocation is recorded as partial progress and
// absorbed; nil and every other error are returned unchanged.
func (r *pruneRun) classifyInterruption(ctx context.Context, err error) error {
	if err == nil || !prunefacts.Interrupted(ctx, err) {
		return err
	}
	r.interrupted = true
	return nil
}

// stopForInterruption records the invocation's own cancellation, checked
// before each task, and reports whether the run must stop.
func (r *pruneRun) stopForInterruption(ctx context.Context) bool {
	if ctx.Err() == nil {
		return false
	}
	r.interrupted = true
	return true
}

// recordAssessment classifies one task. An interrupted invocation or a failed
// release stops the run before it can borrow the store for another task.
func (r *pruneRun) recordAssessment(ctx context.Context, id string, decision retention.Decision, err error) (bool, error) {
	switch {
	case err == nil:
		r.tally.RecordDecision(decision)
	case taskdir.CleanupFault(err):
		r.recordFault(id, pruneFaultCode(err), err)
		r.cleanupFailed = true
		return true, nil
	case prooferr.AllErrorCauses(err, func(cause error) bool { return prooferr.DecisionIs(cause, taskretirement.ErrTaskPruned) }):
		// A retirement record exists while its directory is still listed: an
		// interrupted retirement that the next --apply completes.
		r.tally.CleanupPending++
	case prunefacts.Interrupted(ctx, err):
		r.interrupted = true
		return true, nil
	case prunepolicy.BusyOnly(err):
		r.tally.RecordDecision(retention.Refused(retention.ReasonOwnerBusy))
	case task.RecordAbsent(err):
		// A partially created or vanished directory has no closure proof.
		r.tally.RecordDecision(retention.Refused(retention.ReasonClosureUnproven))
	default:
		r.recordFault(id, pruneFaultCode(err), err)
	}
	return false, nil
}

// sizeFault records an unreadable size as a per-task fault; an interruption
// is partial progress. Neither stops the run with an error.
func (r *pruneRun) sizeFault(ctx context.Context, id string, err error) {
	if r.classifyInterruption(ctx, err) == nil {
		return
	}
	r.tally.RecordSizeFault()
	r.noteFault(id, "size_unreadable", err)
}

func (r *pruneRun) recordFault(id, code string, cause error) {
	r.tally.RecordFault()
	r.noteFault(id, code, cause)
}

func (r *pruneRun) noteFault(id, code string, cause error) {
	if len(r.faults) < pruneFaultLimit {
		r.faults = append(r.faults, taskprune.Fault{TaskID: id, ReasonCode: code})
	}
	r.causes = append(r.causes, cause)
}

// failure classifies all causes together before attaching the first task's
// public fact. A later failed proof invalidates competing verdicts, never the
// observation that an earlier task faulted.
func (r *pruneRun) failure(runErr error) error {
	if r.tally.Faulted == 0 {
		return prooferr.JoinOutcome(runErr)
	}
	first := r.faults[0]
	cause := prooferr.Classify(task.ErrEvidenceFault, append(r.causes, runErr)...)
	return &controlfact.ControlFactError{ResourceKind: "task", ResourceID: first.TaskID, FactKind: "task_retirement", Name: "tasks/" + first.TaskID, ReasonCode: first.ReasonCode, NextAction: prunepolicy.NextReport, Cause: cause}
}

// pruneFaultCode is the stable public class of a per-task fault. A conflict
// joined to a failed proof is unproven, so it reports the proof failure.
func pruneFaultCode(err error) string {
	switch {
	case prooferr.DecisionIs(err, taskretirement.ErrTaskRetirementConflict):
		return "retirement_conflict"
	case errors.Is(err, prooferr.ErrUncertainDurability):
		return "durability_uncertain"
	default:
		return "evidence_fault"
	}
}

// apply retires eligible tasks in bounded batches. Each batch holds bootstrap
// EX, takes one fresh queue snapshot and releases the lease before the next.
// A retirement of uncertain durability defers all reclamation to a later run.
func (r *pruneRun) apply(ctx context.Context, ids []string, env Environment) error {
	if env.batchTasks < 1 || env.batchDuration <= 0 {
		return fmt.Errorf("%w: prune batch bounds must be positive", task.ErrInvariantFault)
	}
	if err := r.retireAll(ctx, ids, env); err != nil || r.stopped() || r.retirementUncertain {
		return prooferr.JoinOutcome(err, r.countPendingReclamation(ctx))
	}
	return r.reclaim(ctx, env)
}

// stopped reports that the run must not start further work.
func (r *pruneRun) stopped() bool {
	return r.interrupted || r.blocked != "" || r.cleanupFailed
}

// withMutationBatch runs mutate under the root bootstrap EX once no
// supervisor transition is pending. Transition writers hold that same lease,
// so the batch runs wholly before or wholly after any transition. A pending
// transition, or an absent lease when the run requires one, blocks the run
// without calling mutate. A root without a lease keeps the lock-free fallback
// otherwise: it has no observable queue, so nothing fresh is eligible there.
func (r *pruneRun) withMutationBatch(ctx context.Context, env Environment, mutate func(context.Context, bool) error) error {
	return r.withBootstrap(ctx, env, func(locked context.Context, entered bool) error {
		if !entered {
			if r.automatic != nil {
				r.blocked = pruneBlockedNoBootstrap
				return nil
			}
			return mutate(locked, false)
		}
		pending, err := env.transitionPending(r.store)
		if err != nil {
			return pruneTransitionError(locked, r.store.RootID, err)
		}
		if pending {
			r.blocked = pruneBlockedTransition
			return nil
		}
		return mutate(locked, true)
	})
}

// pruneTransitionError reports unreadable transition records. They never
// read as clear, so the run stops for inspection.
func pruneTransitionError(ctx context.Context, rootID string, err error) error {
	if prunefacts.Interrupted(ctx, err) {
		return err
	}
	return &controlfact.ControlFactError{ResourceKind: "root", ResourceID: rootID, FactKind: "runtime_transition", Name: "supervisor", ReasonCode: "runtime_transition_unobserved", NextAction: prunepolicy.NextReport, Cause: err}
}

// retireAll runs the batches until every task is attempted or the run stops.
func (r *pruneRun) retireAll(ctx context.Context, ids []string, env Environment) error {
	remaining := ids
	for len(remaining) > 0 {
		if r.stopForInterruption(ctx) {
			return nil
		}
		err := r.withMutationBatch(ctx, env, func(locked context.Context, entered bool) error {
			queue := prunefacts.Queue{}
			if entered {
				var observeErr error
				if queue, observeErr = env.observeQueue(locked, r.store); observeErr != nil {
					return observeErr
				}
			}
			var batchErr error
			var attempted int
			remaining, attempted, batchErr = r.retireBatch(locked, remaining, prunefacts.NewGuard(r.store, queue, r.schedule), env)
			if attempted > 0 {
				r.noteQueue(queue)
			}
			return batchErr
		})
		if err != nil {
			return r.classifyInterruption(ctx, err)
		}
		if r.stopped() {
			return nil
		}
	}
	return nil
}

// countPendingReclamation adds the retired entries still awaiting removal
// after a stopped run. The listing is one bounded local read, so it runs
// detached from the cancelled invocation to report what a rerun reclaims.
func (r *pruneRun) countPendingReclamation(ctx context.Context) error {
	pending, err := r.store.PendingRetirementReclamationContext(context.WithoutCancel(ctx))
	r.tally.CleanupPending += pending
	return err
}

// retireBatch retires tasks until the batch bound. It returns the rest and
// how many tasks it attempted against this batch's queue snapshot.
func (r *pruneRun) retireBatch(ctx context.Context, ids []string, guard taskdir.RetirementGuard, env Environment) (rest []string, attempted int, err error) {
	started := time.Now()
	for ; attempted < env.batchTasks && len(ids) > 0; ids = ids[1:] {
		if attempted > 0 && time.Since(started) >= env.batchDuration {
			break
		}
		if r.stopForInterruption(ctx) {
			return ids, attempted, nil
		}
		attempted++
		if err = r.retire(ctx, ids[0], guard); err != nil {
			return ids, attempted, err
		}
		if r.stopped() {
			return ids, attempted, nil
		}
	}
	return ids, attempted, nil
}

// retire activates retention only after proving eligibility under retirement's
// own exclusions. Activation is permanent and precedes the first retirement
// record, so an interrupted run can activate the feature without retiring a
// task. Failed activation stops the run.
func (r *pruneRun) retire(ctx context.Context, id string, guard taskdir.RetirementGuard) error {
	result, err := r.store.RetireTaskContext(ctx, id, r.cutoff, guard)
	if errors.Is(err, taskdir.ErrTaskRetentionInactive) {
		decision, proofErr := r.store.ProveTaskRetirementContext(ctx, id, r.cutoff, guard)
		if proofErr != nil || !decision.Eligible {
			return r.retirementFault(ctx, id, decision, proofErr)
		}
		if err = r.store.EnableTaskRetentionContext(ctx); err != nil {
			return pruneActivationError(ctx, r.store.RootID, err)
		}
		result, err = r.store.RetireTaskContext(ctx, id, r.cutoff, guard)
	}
	if err != nil {
		return r.retirementFault(ctx, id, result.Decision, err)
	}
	r.tally.RecordDecision(result.Decision)
	if !result.Retired {
		return nil
	}
	r.tally.Retired++
	if result.CleanupPending {
		size, sizeErr := r.store.RetiredTaskLogicalBytesContext(ctx, id)
		if sizeErr != nil {
			r.sizeFault(ctx, id, sizeErr)
			return nil
		}
		r.tally.LogicalRetired += size
	}
	return nil
}

// retirementFault records the outcome of one task's failed retirement or
// candidate proof. Either proof failing leaves this run's retirements
// uncertain, so the run reclaims nothing; a later apply proves them first.
func (r *pruneRun) retirementFault(ctx context.Context, id string, decision retention.Decision, err error) error {
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		r.retirementUncertain = true
	}
	_, recordErr := r.recordAssessment(ctx, id, decision, err)
	return recordErr
}

func pruneActivationError(ctx context.Context, rootID string, err error) error {
	if prunefacts.Interrupted(ctx, err) {
		return err
	}
	if prunepolicy.BusyOnly(err) {
		return &controlfact.ControlFactError{ResourceKind: "root", ResourceID: rootID, FactKind: "maintenance_lease", Name: "task-retention", ReasonCode: "maintenance_busy", NextAction: prunepolicy.NextRerun, Cause: err}
	}
	return &controlfact.ControlFactError{ResourceKind: "root", ResourceID: rootID, FactKind: "root_feature", Name: rootfeature.TaskRetentionFeature, ReasonCode: "retention_activation_failed", NextAction: prunepolicy.NextReport, Cause: err}
}

// reclaim removes retired directories in bounded mutation batches, each
// under the bootstrap lease and transition gate like retirement. Busy entries
// stay pending; any other preserved entry is a conflict to inspect.
func (r *pruneRun) reclaim(ctx context.Context, env Environment) error {
	pendingBefore := r.tally.CleanupPending
	after := ""
	for {
		var reclaimed taskdir.ReclaimResult
		err := r.withMutationBatch(ctx, env, func(locked context.Context, _ bool) error {
			var reclaimErr error
			reclaimed, reclaimErr = r.store.ReclaimRetiredTasksContext(locked, after, env.batchTasks, env.batchDuration)
			return reclaimErr
		})
		r.tally.Reclaimed += len(reclaimed.Reclaimed)
		for _, pending := range reclaimed.Pending {
			r.tally.CleanupPending++
			r.cleanup[pending.Reason]++
			if pending.Reason != taskdir.ReclaimPendingBusy {
				r.recordFault(pending.Name, pending.Reason, prooferr.JoinOutcome(fmt.Errorf("retired task %s cleanup pending: %s", pending.Name, pending.Reason), pending.Cause))
			}
		}
		err = r.classifyInterruption(ctx, err)
		if err != nil && !r.interrupted && prunepolicy.BusyOnly(err) {
			// Another owner holds the namespace for this pass. Like a busy
			// entry, the remaining trash waits for a later apply.
			return r.deferBusyReclamation(ctx, pendingBefore)
		}
		if err != nil || r.stopped() {
			// A stopped pass lists neither its failing nor its unvisited
			// entries; count every remaining entry instead.
			r.tally.CleanupPending = pendingBefore
			return prooferr.JoinOutcome(err, r.countPendingReclamation(ctx))
		}
		if !reclaimed.More {
			return nil
		}
		after = reclaimed.Last
	}
}

// deferBusyReclamation counts every remaining trash entry as cleanup pending.
// Entries earlier passes already reported keep their reasons; the rest are
// busy.
func (r *pruneRun) deferBusyReclamation(ctx context.Context, pendingBefore int) error {
	reported := r.tally.CleanupPending - pendingBefore
	r.tally.CleanupPending = pendingBefore
	if err := r.countPendingReclamation(ctx); err != nil {
		return err
	}
	if busy := r.tally.CleanupPending - pendingBefore - reported; busy > 0 {
		r.cleanup[taskdir.ReclaimPendingBusy] += busy
	}
	return nil
}

// finish derives the response from the run. A pure interruption is partial
// progress, not a fault; per-task faults keep their stable codes.
func (r *pruneRun) finish(ctx context.Context, response controlresponse.Envelope, err error) (controlresponse.Envelope, int, error) {
	report := response.TaskPrune
	err = r.classifyInterruption(ctx, err)
	tally := r.tally
	report.Counts = taskprune.Counts{Examined: tally.Examined, Eligible: tally.Eligible, Retired: tally.Retired, Reclaimed: tally.Reclaimed, CleanupPending: tally.CleanupPending, Refused: tally.Refused(), Faulted: tally.Faulted}
	for reason, count := range tally.Refusals {
		report.Refusals[string(reason)] = count
	}
	report.Bytes = taskprune.Bytes{LogicalCandidates: tally.LogicalCandidates, LogicalRetired: tally.LogicalRetired}
	report.QueueObservation, report.ScheduleObservation = r.queueState, r.schedule.State()
	if report.QueueObservation == "" {
		report.QueueObservation = prunefacts.Unavailable
	}
	report.Faults, report.FaultsTruncated = r.faults, tally.Faulted > len(r.faults)
	if len(r.cleanup) > 0 {
		report.CleanupPending = maps.Clone(r.cleanup)
	}
	report.Interrupted = r.interrupted
	report.Complete = err == nil && !r.stopped()
	err = r.failure(err)
	switch {
	case err != nil:
		report.NextAction = prunepolicy.NextReport
		commandfailure.Set(&response, err)
		return response, 1, err
	case r.interrupted:
		report.NextAction = prunepolicy.NextRerun
		return response, 3, nil
	case r.blocked != "":
		report.ReasonCode, report.NextAction = r.blocked, prunepolicy.NextRerun
		return response, 3, nil
	}
	return response, 0, nil
}
