package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/retention"
	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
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
	pruneNextRerun   = "rerun_prune"
	pruneNextReport  = "stop_and_report"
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

// TaskPruneResponse reports one prune invocation. Counts are this
// invocation's observations; byte totals are logical sizes, never freed space.
type TaskPruneResponse struct {
	Action              string           `json:"action"`
	Mode                string           `json:"mode"`
	Cutoff              string           `json:"cutoff"`
	Counts              TaskPruneCounts  `json:"counts"`
	Refusals            map[string]int   `json:"refusals"`
	Bytes               TaskPruneBytes   `json:"bytes"`
	QueueObservation    string           `json:"queue_observation"`
	ScheduleObservation string           `json:"schedule_observation"`
	Complete            bool             `json:"complete"`
	Interrupted         bool             `json:"interrupted"`
	NextAction          string           `json:"next_action,omitempty"`
	ReasonCode          string           `json:"reason_code,omitempty"`
	Faults              []TaskPruneFault `json:"faults,omitempty"`
	FaultsTruncated     bool             `json:"faults_truncated,omitempty"`
	CleanupPending      map[string]int   `json:"cleanup_pending_reasons,omitempty"`
}

type TaskPruneCounts struct {
	Examined       int `json:"examined"`
	Eligible       int `json:"eligible"`
	Retired        int `json:"retired"`
	Reclaimed      int `json:"reclaimed"`
	CleanupPending int `json:"cleanup_pending"`
	Refused        int `json:"refused"`
	Faulted        int `json:"faulted"`
}

type TaskPruneBytes struct {
	LogicalCandidates int64 `json:"logical_candidates"`
	LogicalRetired    int64 `json:"logical_retired"`
}

// TaskPruneFault names one task or retention entry that could not be
// assessed or retired. It carries a stable code, never a private cause.
type TaskPruneFault struct {
	TaskID     string `json:"task_id"`
	ReasonCode string `json:"reason_code"`
}

// pruneEnvironment is the command's clock and supervisor queue edge.
type pruneEnvironment struct {
	now func() time.Time
	// observeQueue runs under the root bootstrap lease and returns one
	// complete queue snapshot, or an unobserved queue.
	observeQueue func(context.Context, *taskdir.Store) (pruneQueue, error)
	// transitionPending reads the persisted supervisor transition records.
	// It runs under the root bootstrap lease, which their writers hold.
	transitionPending func(*taskdir.Store) (bool, error)
	// batchTasks and batchDuration bound one bootstrap-lease batch.
	batchTasks    int
	batchDuration time.Duration
}

func productionPruneEnvironment(deps Dependencies) pruneEnvironment {
	return pruneEnvironment{now: time.Now, observeQueue: func(locked context.Context, store *taskdir.Store) (pruneQueue, error) {
		return observePrivatePruneQueue(locked, store, deps)
	}, transitionPending: privatePruneTransitionPending, batchTasks: pruneBatchTasks, batchDuration: pruneBatchDuration}
}

func privatePruneTransitionPending(store *taskdir.Store) (bool, error) {
	return pueue.PrivateRuntimeTransitionPending(store.Root)
}

// observePrivatePruneQueue probes the root's published private supervisor
// without starting or recovering it. Anything short of a complete snapshot is
// an unobserved queue; only an interruption is returned.
func observePrivatePruneQueue(locked context.Context, store *taskdir.Store, deps Dependencies) (queue pruneQueue, resultErr error) {
	binding, found, err := pueue.ReadPrivateSupervisorBinding(store.Root)
	if err != nil || !found {
		return pruneQueue{}, nil
	}
	client, err := pueue.ProbeSavedPrivateMaintenanceWithLock(locked, store.Root, binding, supervisorControlOptions(deps), func(context.Context) (string, string, error) {
		return migrationSupervisorPair(deps.supervisorLookup())
	})
	if err != nil || client == nil {
		return pruneQueue{}, pruneInterruption(locked, err)
	}
	defer func() {
		resultErr = errors.Join(resultErr, pruneInterruption(locked, client.CloseAfterPending(resultErr)))
	}()
	snapshot, err := client.Snapshot(locked)
	if err != nil {
		return pruneQueue{}, pruneInterruption(locked, err)
	}
	return pruneQueueFromJobs(store.RootID, snapshot.Jobs), nil
}

func pruneInterruption(ctx context.Context, err error) error {
	if err != nil && pruneInterrupted(ctx, err) {
		return err
	}
	return nil
}

func tasksCommandContext(ctx context.Context, a Arguments, deps Dependencies) commandResult {
	return pruneTasksContext(ctx, a, deps, productionPruneEnvironment(deps))
}

// pruneRun is one invocation's mutable progress. Only the command goroutine
// writes it; the response is derived once at the end.
type pruneRun struct {
	store       *taskdir.Store
	cutoff      time.Time
	tally       retention.Tally
	faults      []TaskPruneFault
	interrupted bool
	// requireBootstrap and blocked: see pruneRequireBootstrap and the
	// pruneBlocked reasons. blocked is set once and stops all mutation.
	requireBootstrap bool
	blocked          string
	schedule         pruneSchedule
	queueState       string
	cleanup          map[string]int
}

func pruneTasksContext(ctx context.Context, a Arguments, deps Dependencies, env pruneEnvironment) (result commandResult) {
	response := newResponse("tasks")
	mode := pruneModePreview
	if a.PruneApply {
		mode = pruneModeApply
	}
	cutoff := env.now().UTC().Add(-a.pruneAge)
	report := &TaskPruneResponse{Action: "prune", Mode: mode, Cutoff: cutoff.Format(time.RFC3339Nano), Refusals: map[string]int{}}
	response.TaskPrune = report
	root, err := tasklifecycle.ResolveRoot(a.Root)
	if err != nil {
		return failed(response, err, 1)
	}
	registry := deps.storeDependencies().registry()
	run := &pruneRun{cutoff: cutoff, tally: retention.NewTally(), cleanup: map[string]int{}, requireBootstrap: a.pruneRequireBootstrap}
	store, err := openPruneStore(ctx, root, registry, a.PruneApply)
	if err != nil {
		if pruneInterrupted(ctx, err) {
			return run.finish(ctx, response, err)
		}
		return failed(response, pruneRootError(err), 1)
	}
	defer func() { mergeCommandClose(&result, store.Close) }()
	response.RootID, run.store = store.RootID, store
	closeSchedule, err := run.openSchedule(ctx, root, registry)
	if err != nil {
		return run.finish(ctx, response, err)
	}
	defer func() { mergeCommandClose(&result, closeSchedule) }()
	ids, err := store.TaskIDs(ctx)
	if err != nil {
		return run.finish(ctx, response, err)
	}
	if a.PruneApply {
		err = run.apply(ctx, ids, env)
	} else {
		err = run.preview(ctx, ids, env)
	}
	return run.finish(ctx, response, err)
}

// openPruneStore never initializes a root. A preview opens metadata only and
// runs no filesystem probe; apply uses the normal probed opener.
func openPruneStore(ctx context.Context, root string, registry predicate.Registry, apply bool) (*taskdir.Store, error) {
	if apply {
		return taskdir.OpenStoreWithPredicatesContext(ctx, root, registry)
	}
	return taskdir.OpenExistingStoreMetadataContext(ctx, root, registry)
}

func pruneRootError(err error) error {
	if task.RecordAbsent(err) {
		return &task.ControlFactError{ResourceKind: "root", FactKind: "state_root", Name: "root.json", ReasonCode: "state_root_not_initialized", NextAction: "check_root", Cause: err}
	}
	return err
}

// openSchedule opens the scheduler store read-only once per invocation. An
// absent store has no occurrences; any other failure leaves the schedule
// unavailable so affected tasks are refused, never assumed unscheduled.
func (r *pruneRun) openSchedule(ctx context.Context, root string, registry predicate.Registry) (func() error, error) {
	noClose := func() error { return nil }
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry)
	if err != nil {
		return noClose, err
	}
	store, err := scheduler.OpenReadOnly(ctx, reader)
	switch {
	case err == nil:
		r.schedule = pruneSchedule{reader: store, state: pruneOwnerObserved}
		return func() error { return errors.Join(store.Close(), reader.Close()) }, nil
	case errors.Is(err, fs.ErrNotExist):
		r.schedule = pruneSchedule{state: pruneOwnerAbsent}
	case pruneInterrupted(ctx, err):
		return noClose, errors.Join(err, reader.Close())
	default:
		r.schedule = pruneSchedule{state: pruneOwnerUnavailable}
	}
	return reader.Close, nil
}

func (r *pruneRun) guard(queue pruneQueue) pruneFactGuard {
	return pruneFactGuard{store: r.store, queue: queue, schedule: r.schedule}
}

// noteQueue records the observation of a snapshot that examined tasks. The
// report keeps the weakest: observed only if every such snapshot was.
func (r *pruneRun) noteQueue(queue pruneQueue) {
	if state := queue.state(); r.queueState == "" || state != pruneOwnerObserved {
		r.queueState = state
	}
}

// preview assesses every task passively against one queue snapshot. Closed
// tasks gain no queue row, so an older snapshot can only over-refuse.
func (r *pruneRun) preview(ctx context.Context, ids []string, env pruneEnvironment) error {
	queue, err := r.observeQueue(ctx, env)
	if err != nil {
		return err
	}
	r.noteQueue(queue)
	guard := r.guard(queue)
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
				return r.sizeFault(ctx, id, sizeErr)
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
func (r *pruneRun) observeQueue(ctx context.Context, env pruneEnvironment) (pruneQueue, error) {
	var queue pruneQueue
	err := r.withBootstrap(ctx, func(locked context.Context, entered bool) error {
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
func (r *pruneRun) withBootstrap(ctx context.Context, action func(context.Context, bool) error) error {
	entered := false
	err := pueue.WithExistingBootstrapLockContext(ctx, r.store.Root, func(locked context.Context) error {
		entered = true
		return action(locked, true)
	})
	if !entered && (errors.Is(err, pueue.ErrPrivateSupervisorNotInitialized) || task.RecordAbsent(err)) {
		return action(ctx, false)
	}
	return err
}

// classifyInterruption is the run's one interruption rule: a pure
// interruption of this invocation is recorded as partial progress and
// absorbed; nil and every other error are returned unchanged.
func (r *pruneRun) classifyInterruption(ctx context.Context, err error) error {
	if err == nil || !pruneInterrupted(ctx, err) {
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

// recordAssessment classifies one passive assessment. It returns stop when the
// invocation was interrupted.
func (r *pruneRun) recordAssessment(ctx context.Context, id string, decision retention.Decision, err error) (bool, error) {
	switch {
	case err == nil:
		r.tally.RecordDecision(decision)
	case errors.Is(err, task.ErrTaskPruned):
		// A retirement record exists while its directory is still listed: an
		// interrupted retirement that the next --apply completes.
		r.tally.CleanupPending++
	case pruneInterrupted(ctx, err):
		r.interrupted = true
		return true, nil
	case pruneBusyOnly(err):
		r.tally.RecordDecision(retention.Refused(retention.ReasonOwnerBusy))
	case task.RecordAbsent(err):
		// A partially created or vanished directory has no closure proof.
		r.tally.RecordDecision(retention.Refused(retention.ReasonClosureUnproven))
	default:
		r.recordFault(id, pruneFaultCode(err))
	}
	return false, nil
}

// sizeFault records an unreadable size as a per-task fault; an interruption
// is partial progress. Neither stops the run with an error.
func (r *pruneRun) sizeFault(ctx context.Context, id string, err error) error {
	if r.classifyInterruption(ctx, err) == nil {
		return nil
	}
	r.recordFault(id, "size_unreadable")
	return nil
}

func (r *pruneRun) recordFault(id, code string) {
	r.tally.RecordFault()
	if len(r.faults) < pruneFaultLimit {
		r.faults = append(r.faults, TaskPruneFault{TaskID: id, ReasonCode: code})
	}
}

func pruneBusyOnly(err error) bool {
	return task.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, task.ErrLockBusy) })
}

// pruneFaultCode is the stable public class of a per-task fault.
func pruneFaultCode(err error) string {
	switch {
	case errors.Is(err, taskdir.ErrTaskRetirementConflict):
		return "retirement_conflict"
	case errors.Is(err, task.ErrUncertainDurability):
		return "durability_uncertain"
	default:
		return "evidence_fault"
	}
}

// apply retires eligible tasks in bounded batches. Each batch holds bootstrap
// EX, takes one fresh queue snapshot and releases the lease before the next.
func (r *pruneRun) apply(ctx context.Context, ids []string, env pruneEnvironment) error {
	if env.batchTasks < 1 || env.batchDuration <= 0 {
		return fmt.Errorf("%w: prune batch bounds must be positive", task.ErrInvariantFault)
	}
	if err := r.retireAll(ctx, ids, env); err != nil || r.stopped() {
		return errors.Join(err, r.countPendingReclamation(ctx))
	}
	return r.reclaim(ctx, env)
}

// stopped reports that the run must not start further work.
func (r *pruneRun) stopped() bool {
	return r.interrupted || r.blocked != ""
}

// withMutationBatch runs mutate under the root bootstrap EX once no
// supervisor transition is pending. Transition writers hold that same lease,
// so the batch runs wholly before or wholly after any transition. A pending
// transition, or an absent lease when the run requires one, blocks the run
// without calling mutate. A root without a lease keeps the lock-free fallback
// otherwise: it has no observable queue, so nothing fresh is eligible there.
func (r *pruneRun) withMutationBatch(ctx context.Context, env pruneEnvironment, mutate func(context.Context, bool) error) error {
	return r.withBootstrap(ctx, func(locked context.Context, entered bool) error {
		if !entered {
			if r.requireBootstrap {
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
	if pruneInterrupted(ctx, err) {
		return err
	}
	return &task.ControlFactError{ResourceKind: "root", ResourceID: rootID, FactKind: "runtime_transition", Name: "supervisor", ReasonCode: "runtime_transition_unobserved", NextAction: pruneNextReport, Cause: err}
}

// retireAll runs the batches until every task is attempted or the run stops.
func (r *pruneRun) retireAll(ctx context.Context, ids []string, env pruneEnvironment) error {
	remaining := ids
	for len(remaining) > 0 {
		if r.stopForInterruption(ctx) {
			return nil
		}
		err := r.withMutationBatch(ctx, env, func(locked context.Context, entered bool) error {
			queue := pruneQueue{}
			if entered {
				var observeErr error
				if queue, observeErr = env.observeQueue(locked, r.store); observeErr != nil {
					return observeErr
				}
			}
			var batchErr error
			var attempted int
			remaining, attempted, batchErr = r.retireBatch(locked, remaining, r.guard(queue), env)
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
func (r *pruneRun) retireBatch(ctx context.Context, ids []string, guard pruneFactGuard, env pruneEnvironment) (rest []string, attempted int, err error) {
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
		if r.interrupted {
			return ids, attempted, nil
		}
	}
	return ids, attempted, nil
}

// retire attempts one task. Retention is activated only when the first task
// is proven eligible, so an apply that retires nothing leaves the root as it
// was. A failed activation stops the run.
func (r *pruneRun) retire(ctx context.Context, id string, guard pruneFactGuard) error {
	result, err := r.store.RetireTaskContext(ctx, id, r.cutoff, guard)
	if errors.Is(err, taskdir.ErrTaskRetentionInactive) {
		decision, assessErr := r.store.AssessTaskRetirementContext(ctx, id, r.cutoff, guard)
		if assessErr != nil || !decision.Eligible {
			_, recordErr := r.recordAssessment(ctx, id, decision, assessErr)
			return recordErr
		}
		if err = r.store.EnableTaskRetentionContext(ctx); err != nil {
			return pruneActivationError(ctx, r.store.RootID, err)
		}
		result, err = r.store.RetireTaskContext(ctx, id, r.cutoff, guard)
	}
	if err != nil {
		_, recordErr := r.recordAssessment(ctx, id, result.Decision, err)
		return recordErr
	}
	r.tally.RecordDecision(result.Decision)
	if !result.Retired {
		return nil
	}
	r.tally.Retired++
	if result.CleanupPending {
		size, sizeErr := r.store.RetiredTaskLogicalBytesContext(ctx, id)
		if sizeErr != nil {
			return r.sizeFault(ctx, id, sizeErr)
		}
		r.tally.LogicalRetired += size
	}
	return nil
}

func pruneActivationError(ctx context.Context, rootID string, err error) error {
	if pruneInterrupted(ctx, err) {
		return err
	}
	if pruneBusyOnly(err) {
		return &task.ControlFactError{ResourceKind: "root", ResourceID: rootID, FactKind: "maintenance_lease", Name: "task-retention", ReasonCode: "maintenance_busy", NextAction: pruneNextRerun, Cause: err}
	}
	return &task.ControlFactError{ResourceKind: "root", ResourceID: rootID, FactKind: "root_feature", Name: task.TaskRetentionFeature, ReasonCode: "retention_activation_failed", NextAction: pruneNextReport, Cause: err}
}

// reclaim removes retired directories in bounded mutation batches, each
// under the bootstrap lease and transition gate like retirement. Busy entries
// stay pending; any other preserved entry is a conflict to inspect.
func (r *pruneRun) reclaim(ctx context.Context, env pruneEnvironment) error {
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
				r.recordFault(pending.Name, pending.Reason)
			}
		}
		err = r.classifyInterruption(ctx, err)
		if err != nil && !r.interrupted && pruneBusyOnly(err) {
			// Another owner holds the namespace for this pass. Like a busy
			// entry, the remaining trash waits for a later apply.
			return r.deferBusyReclamation(ctx, pendingBefore)
		}
		if err != nil || r.stopped() {
			// A stopped pass lists neither its failing nor its unvisited
			// entries; count every remaining entry instead.
			r.tally.CleanupPending = pendingBefore
			return errors.Join(err, r.countPendingReclamation(ctx))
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
func (r *pruneRun) finish(ctx context.Context, response Response, err error) commandResult {
	report := response.TaskPrune
	err = r.classifyInterruption(ctx, err)
	tally := r.tally
	report.Counts = TaskPruneCounts{Examined: tally.Examined, Eligible: tally.Eligible, Retired: tally.Retired, Reclaimed: tally.Reclaimed, CleanupPending: tally.CleanupPending, Refused: tally.Refused(), Faulted: tally.Faulted}
	for reason, count := range tally.Refusals {
		report.Refusals[string(reason)] = count
	}
	report.Bytes = TaskPruneBytes{LogicalCandidates: tally.LogicalCandidates, LogicalRetired: tally.LogicalRetired}
	report.QueueObservation, report.ScheduleObservation = r.queueState, r.schedule.state
	if report.QueueObservation == "" {
		report.QueueObservation = pruneOwnerUnavailable
	}
	if report.ScheduleObservation == "" {
		report.ScheduleObservation = pruneOwnerUnavailable
	}
	report.Faults, report.FaultsTruncated = r.faults, tally.Faulted > len(r.faults)
	if len(r.cleanup) > 0 {
		report.CleanupPending = maps.Clone(r.cleanup)
	}
	report.Interrupted = r.interrupted
	report.Complete = err == nil && !r.stopped()
	switch {
	case err != nil:
		report.NextAction = pruneNextReport
		return failed(response, err, 1)
	case r.interrupted:
		report.NextAction = pruneNextRerun
		return commandResult{response: response, code: 3}
	case tally.Faulted > 0:
		report.NextAction = pruneNextReport
		first := r.faults[0]
		return failed(response, &task.ControlFactError{ResourceKind: "task", ResourceID: first.TaskID, FactKind: "task_retirement", Name: "tasks/" + first.TaskID, ReasonCode: first.ReasonCode, NextAction: pruneNextReport, Cause: fmt.Errorf("%w: %d task(s) could not be assessed or retired", task.ErrEvidenceFault, tally.Faulted)}, 1)
	case r.blocked != "":
		report.ReasonCode, report.NextAction = r.blocked, pruneNextRerun
		return commandResult{response: response, code: 3}
	}
	return commandResult{response: response}
}

// pruneRefusalReasons lists refusal reasons in stable order for human output.
func pruneRefusalReasons(refusals map[string]int) []string {
	return slices.Sorted(maps.Keys(refusals))
}

func writeHumanTaskPrune(output *strings.Builder, report *TaskPruneResponse) {
	if report == nil {
		return
	}
	counts := report.Counts
	fmt.Fprintf(output, "prune mode=%s cutoff=%s complete=%t interrupted=%t examined=%d eligible=%d retired=%d reclaimed=%d cleanup_pending=%d refused=%d faulted=%d logical_candidate_bytes=%d logical_retired_bytes=%d queue=%s schedule=%s",
		report.Mode, report.Cutoff, report.Complete, report.Interrupted, counts.Examined, counts.Eligible, counts.Retired, counts.Reclaimed, counts.CleanupPending, counts.Refused, counts.Faulted, report.Bytes.LogicalCandidates, report.Bytes.LogicalRetired, report.QueueObservation, report.ScheduleObservation)
	if report.ReasonCode != "" {
		fmt.Fprintf(output, " reason_code=%s", report.ReasonCode)
	}
	if report.NextAction != "" {
		fmt.Fprintf(output, " next_action=%s", report.NextAction)
	}
	output.WriteByte('\n')
	for _, reason := range pruneRefusalReasons(report.Refusals) {
		fmt.Fprintf(output, "refused reason=%s count=%d\n", reason, report.Refusals[reason])
	}
	for _, fault := range report.Faults {
		fmt.Fprintf(output, "fault task_id=%s reason_code=%s\n", fault.TaskID, fault.ReasonCode)
	}
}
