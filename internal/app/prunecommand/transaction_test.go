package prunecommand

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	taskprune "github.com/hishamkaram/delegation-layer/internal/app/prune"
	"github.com/hishamkaram/delegation-layer/internal/app/prunecommand/testsupport/pruneproof"
	"github.com/hishamkaram/delegation-layer/internal/app/prunefacts"
	prunefixture "github.com/hishamkaram/delegation-layer/internal/app/prunefacts/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/prunepolicy"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/lockfault"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rootstatus"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/retention"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/retirementfault"
)

func TestTasksPrunePreviewIsPassive(t *testing.T) {
	f := newPruneFixture(t)
	closed := []string{f.Task(t, true), f.Task(t, true)}
	open := f.Task(t, false)
	before := rootstatus.Snapshot(t, f.Root)
	report := requirePruneReport(t, f.prune(t, t.Context(), false, f.environment(nil)), 0)
	if !reflect.DeepEqual(before, rootstatus.Snapshot(t, f.Root)) {
		t.Fatal("preview changed the state root")
	}
	want := taskprune.Counts{Examined: 3, Eligible: 2, Refused: 1}
	if report.Mode != pruneModePreview || !report.Complete || report.Counts != want || report.Refusals[string(retention.ReasonClosureUnproven)] != 1 {
		t.Fatalf("preview report = %+v", report)
	}
	if report.Bytes.LogicalCandidates <= 0 || report.Bytes.LogicalRetired != 0 {
		t.Fatalf("preview bytes = %+v", report.Bytes)
	}
	if report.ScheduleObservation != prunefacts.Absent || report.QueueObservation != prunefacts.Observed {
		t.Fatalf("owner observations = %s/%s", report.QueueObservation, report.ScheduleObservation)
	}
	for _, id := range append(closed, open) {
		f.RequireRetired(t, id, false)
	}
}

func TestTasksPrunePreviewOfAbsentRootCreatesNothing(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "missing")
	for _, apply := range []bool{false, true} {
		result := observedPrune((Environment{now: time.Now}).Run(t.Context(), root, time.Hour, apply, fixtureRegistry))
		if result.code != 1 || result.response.ControlFact == nil || result.response.ControlFact.ReasonCode != "state_root_not_initialized" {
			t.Fatalf("absent root apply=%t: code=%d fact=%+v err=%v", apply, result.code, result.response.ControlFact, result.err)
		}
		entries, err := os.ReadDir(parent)
		if err != nil || len(entries) != 0 {
			t.Fatalf("absent root was created: %v %v", entries, err)
		}
	}
}

func TestTasksPrunePreviewMatchesApplyAndRerunIsIdempotent(t *testing.T) {
	f := newPruneFixture(t)
	closed := []string{f.Task(t, true), f.Task(t, true), f.Task(t, true)}
	open := f.Task(t, false)
	env := f.environment(nil)
	preview := requirePruneReport(t, f.prune(t, t.Context(), false, env), 0)
	applied := requirePruneReport(t, f.prune(t, t.Context(), true, env), 0)
	if preview.Counts.Eligible != len(closed) || applied.Counts.Retired != preview.Counts.Eligible || applied.Counts.Reclaimed != len(closed) {
		t.Fatalf("preview %+v disagrees with apply %+v", preview.Counts, applied.Counts)
	}
	if !applied.Complete || applied.Counts.CleanupPending != 0 || applied.Bytes.LogicalRetired != preview.Bytes.LogicalCandidates {
		t.Fatalf("apply report = %+v", applied)
	}
	for _, id := range closed {
		f.RequireRetired(t, id, true)
	}
	f.RequireRetired(t, open, false)
	again := requirePruneReport(t, f.prune(t, t.Context(), true, env), 0)
	if again.Counts != (taskprune.Counts{Examined: 1, Refused: 1}) {
		t.Fatalf("rerun changed more history: %+v", again.Counts)
	}
}

func TestTasksPruneApplyRefusesEachExternalFactThroughItsOwner(t *testing.T) {
	f := newPruneFixture(t)
	eligible := f.Task(t, true)
	queued := f.Task(t, true)
	f.QueueRow(queued)
	registered := f.Task(t, true)
	registry := filepath.Join(f.Root, "workspace-registry")
	if err := os.MkdirAll(registry, 0o700); err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, filepath.Join(registry, "task-"+registered+".json"), []byte("{}"))
	scheduled := f.Task(t, true)
	prunefixture.RecordOccurrences(t, f.Store, prunefixture.Occurrence{TaskID: scheduled})
	custody := f.Task(t, false)
	placement := custodyfixture.NewPlacement(t)
	custodyTD, err := f.Store.OpenTask(custody)
	if err != nil {
		t.Fatal(err)
	}
	registration := custodyfixture.RecordLifetime(t, custodyTD, placement, lifetimerecord.LifetimeTerminationCompleted)
	custodyfixture.BindView(t, registration)
	if err = custodyTD.Close(); err != nil {
		t.Fatal(err)
	}

	report := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	for reason, want := range map[retention.Reason]int{
		retention.ReasonQueueRowPresent:    1,
		retention.ReasonWorkspaceBound:     1,
		retention.ReasonScheduleUnresolved: 1,
		retention.ReasonCustodyPending:     1,
	} {
		if report.Refusals[string(reason)] != want {
			t.Errorf("refusal %s = %d, want %d (all %v)", reason, report.Refusals[string(reason)], want, report.Refusals)
		}
	}
	if report.Counts.Retired != 1 || report.ScheduleObservation != prunefacts.Observed {
		t.Fatalf("apply report = %+v", report)
	}
	f.RequireRetired(t, eligible, true)
	for _, id := range []string{queued, registered, scheduled, custody} {
		f.RequireRetired(t, id, false)
	}
	if !custodyfixture.Pending(t, registration) {
		t.Fatal("prune released custody it only observes")
	}
}

func TestTasksPruneApplyRetiresOnlyReleasedFinalOccurrences(t *testing.T) {
	f := newPruneFixture(t)
	final := f.Task(t, true)
	unresolved := f.Task(t, true)
	prunefixture.RecordOccurrences(t, f.Store,
		prunefixture.Occurrence{TaskID: final, Verdict: "committed", Release: scheduleoccurrence.ReleaseClosed},
		prunefixture.Occurrence{TaskID: unresolved, Verdict: "closed_without_outcome", Release: scheduleoccurrence.ReleaseClosed},
	)
	report := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if report.Counts.Retired != 1 || report.Refusals[string(retention.ReasonScheduleUnresolved)] != 1 || report.ScheduleObservation != prunefacts.Observed {
		t.Fatalf("apply report = %+v", report)
	}
	f.RequireRetired(t, final, true)
	f.RequireRetired(t, unresolved, false)
}

func TestTasksPruneWithoutObservableQueueRefusesAndLeavesRootUnmarked(t *testing.T) {
	f := newPruneFixture(t)
	closed := f.Task(t, true)
	if err := os.Remove(filepath.Join(f.Root, ".supervisor", "bootstrap.lock")); err != nil {
		t.Fatal(err)
	}
	rootRecord, err := os.ReadFile(filepath.Join(f.Root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	var observed atomic.Int32
	report := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(&observed)), 0)
	if observed.Load() != 0 || report.QueueObservation != prunefacts.Unavailable || report.Refusals[string(retention.ReasonQueueUnobserved)] != 1 || report.Counts.Retired != 0 {
		t.Fatalf("unobservable queue report = %+v (observations %d)", report, observed.Load())
	}
	after, err := os.ReadFile(filepath.Join(f.Root, "root.json"))
	if err != nil || !bytes.Equal(rootRecord, after) {
		t.Fatalf("apply without an eligible task changed root.json: %v", err)
	}
	f.RequireRetired(t, closed, false)
}

func TestTasksPruneInterruptionIsPartialAndRerunCompletes(t *testing.T) {
	f := newPruneFixture(t)
	closed := []string{f.Task(t, true), f.Task(t, true), f.Task(t, true)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var batches atomic.Int32
	env := f.environment(&batches)
	observe := env.observeQueue
	env.observeQueue = func(locked context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		queue, err := observe(locked, store)
		if batches.Load() == 2 {
			// The second batch is interrupted during its snapshot and
			// examines no task, so its failed snapshot is not reported.
			cancel()
			return prunefacts.Queue{}, nil
		}
		return queue, err
	}
	env.batchTasks = 1
	requireInterruptedAfterFirstBatch(t, f.prune(t, ctx, true, env))
	f.RequireRetired(t, closed[0], true)
	f.RequireRetired(t, closed[1], false)
	rerun := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if !rerun.Complete || rerun.Counts.Retired != 2 || rerun.Counts.Reclaimed != 3 || rerun.Counts.CleanupPending != 0 {
		t.Fatalf("rerun = %+v", rerun)
	}
	for _, id := range closed {
		f.RequireRetired(t, id, true)
	}
}

// An elapsed batch duration ends a batch only between tasks: every batch
// retires at least one task, and the next batches retire the rest.
func TestTasksPruneElapsedBatchDurationLeavesNoTaskBehind(t *testing.T) {
	f := newPruneFixture(t)
	ids := []string{f.Task(t, true), f.Task(t, true), f.Task(t, true)}
	var batches atomic.Int32
	env := f.environment(&batches)
	env.batchDuration = time.Nanosecond
	report := requirePruneReport(t, f.prune(t, t.Context(), true, env), 0)
	if !report.Complete || report.Counts.Retired != len(ids) || report.Counts.Reclaimed != len(ids) || batches.Load() != int32(len(ids)) {
		t.Fatalf("prune = %+v after %d batches; want one task in each batch", report.Counts, batches.Load())
	}
	for _, id := range ids {
		f.RequireRetired(t, id, true)
	}
}

// requireInterruptedAfterFirstBatch requires a clean partial result that
// retired one task, left it for reclamation and reports the examining batch's
// observed snapshot.
func requireInterruptedAfterFirstBatch(t *testing.T, partial pruneObservation) {
	t.Helper()
	report := requirePruneReport(t, partial, 3)
	if partial.err != nil || !report.Interrupted || report.Complete || report.NextAction != prunepolicy.NextRerun || report.Counts.Retired != 1 || report.Counts.Faulted != 0 || len(report.Faults) != 0 {
		t.Fatalf("interrupted apply = %+v err=%v", report, partial.err)
	}
	if report.Counts.Reclaimed != 0 || report.Counts.CleanupPending != 1 {
		t.Fatalf("interrupted apply must report its retired, unreclaimed task: %+v", report.Counts)
	}
	if report.QueueObservation != prunefacts.Observed {
		t.Fatalf("queue_observation = %q, want the examining batch's %q", report.QueueObservation, prunefacts.Observed)
	}
}

// TestTasksPruneReportsTheWeakestExaminingQueueSnapshot proves that an
// unobserved batch that examined a task decides the report in either order,
// so neither the first nor the last snapshot alone is reported.
func TestTasksPruneReportsTheWeakestExaminingQueueSnapshot(t *testing.T) {
	for _, unobservedBatch := range []int32{1, 2} {
		t.Run(fmt.Sprintf("unobserved batch %d", unobservedBatch), func(t *testing.T) {
			f := newPruneFixture(t)
			ids := []string{f.Task(t, true), f.Task(t, true)}
			var batches atomic.Int32
			env := f.environment(&batches)
			observe := env.observeQueue
			env.observeQueue = func(locked context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
				queue, err := observe(locked, store)
				if batches.Load() == unobservedBatch {
					return prunefacts.Queue{}, nil
				}
				return queue, err
			}
			env.batchTasks = 1
			report := requirePruneReport(t, f.prune(t, t.Context(), true, env), 0)
			if report.QueueObservation != prunefacts.Unavailable || report.Counts.Retired != 1 || report.Refusals[string(retention.ReasonQueueUnobserved)] != 1 {
				t.Fatalf("report = %+v", report)
			}
			for i, id := range ids {
				f.RequireRetired(t, id, int32(i+1) != unobservedBatch)
			}
		})
	}
}

// TestTasksPruneReclaimFaultCountsEveryRemainingEntry proves that a reclaim
// stopped by a concrete fault still reports the failing and unvisited
// entries as cleanup_pending, and reports the fault.
func TestTasksPruneReclaimFaultCountsEveryRemainingEntry(t *testing.T) {
	f := newPruneFixture(t)
	for range 3 {
		f.Task(t, true)
	}
	fault := retirementfault.ReclaimAt(2)
	env := f.environment(nil)
	observe := env.observeQueue
	env.observeQueue = func(locked context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		// The command's own store is the one the reclaim pass uses.
		store.SetFaultInjector(fault)
		return observe(locked, store)
	}
	result := f.prune(t, t.Context(), true, env)
	report := requirePruneReport(t, result, 1)
	if result.err == nil || result.response.Error == "" || report.Complete || report.Interrupted || report.NextAction != prunepolicy.NextReport {
		t.Fatalf("faulted reclaim must be reported: err=%v report=%+v", result.err, report)
	}
	if report.Counts.Retired != 3 || report.Counts.Reclaimed != 1 || report.Counts.CleanupPending != 2 {
		t.Fatalf("faulted reclaim counts = %+v, want 1 reclaimed and 2 pending", report.Counts)
	}
	rerun := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if !rerun.Complete || rerun.Counts.Reclaimed != 2 || rerun.Counts.CleanupPending != 0 {
		t.Fatalf("rerun = %+v", rerun)
	}
}

// TestTasksPruneRetiresAClosedLifetimeThroughTheCustodyPort retires an
// executed task whose registration carries a custody placement. The guard
// reads its registration and closure proof while RetireTaskContext holds the
// task's admission, lifetime and run exclusions, so a self-blocking read would
// refuse it as owner_busy instead.
func TestTasksPruneRetiresAClosedLifetimeThroughTheCustodyPort(t *testing.T) {
	f := newPruneFixture(t)
	id := f.Task(t, false)
	td, err := f.Store.OpenTask(id)
	if err != nil {
		t.Fatal(err)
	}
	registration := custodyfixture.RecordLifetime(t, td, custodyfixture.NewPlacement(t), lifetimerecord.LifetimeTerminationCompleted)
	if err = td.Close(); err != nil {
		t.Fatal(err)
	}
	if custodyfixture.Pending(t, registration) {
		t.Fatal("fixture custody is pending before prune")
	}
	report := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if report.Counts.Retired != 1 || report.Counts.Refused != 0 || report.Counts.Faulted != 0 {
		t.Fatalf("closed custody lifetime was not retired: %+v refusals=%v", report.Counts, report.Refusals)
	}
	f.RequireRetired(t, id, true)
}

// Activation is one-way, so the first apply activates retention only for a
// task whose retirement proofs succeed: with the only candidate's proof
// failing the root stays unmarked and nothing is retired, and a rerun
// activates and retires.
func TestTasksPruneFirstApplyActivatesOnlyOnAProvenCandidate(t *testing.T) {
	f := newPruneFixture(t)
	closed := f.Task(t, true)
	rootRecord, err := os.ReadFile(filepath.Join(f.Root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	env := f.environment(nil)
	observe := env.observeQueue
	env.observeQueue = func(locked context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		// The command's own store is the one the retirement uses.
		store.SetFaultInjector(retirementfault.TaskProof(filepath.Join(f.Root, "tasks", closed)))
		return observe(locked, store)
	}
	report := f.prune(t, t.Context(), true, env).response.TaskPrune
	if report == nil || report.Counts.Retired != 0 || len(report.Faults) != 1 || report.Faults[0].TaskID != closed {
		t.Fatalf("apply over an unproven candidate = %+v; want one fault and nothing retired", report)
	}
	after, err := os.ReadFile(filepath.Join(f.Root, "root.json"))
	if err != nil || !bytes.Equal(rootRecord, after) {
		t.Fatalf("apply over an unproven candidate changed root.json: %v", err)
	}
	f.RequireRetired(t, closed, false)

	rerun := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if rerun.Counts.Retired != 1 {
		t.Fatalf("rerun = %+v, want the task retired", rerun)
	}
	f.RequireRetired(t, closed, true)
}

// A retirement whose rename proof failed is uncertain, so the same apply
// reclaims nothing: the retired tree survives until a later apply proves the
// retirement again before deleting it.
func TestTasksPruneDefersReclaimAfterAnUncertainRetirement(t *testing.T) {
	f := newPruneFixture(t)
	id := f.Task(t, true)
	fault := retirementfault.AfterRename(filepath.Join(f.Root, "tasks"))
	env := f.environment(nil)
	observe := env.observeQueue
	env.observeQueue = func(locked context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		store.SetFaultInjector(fault)
		return observe(locked, store)
	}
	report := requirePruneReport(t, f.prune(t, t.Context(), true, env), 1)
	if !fault.Failed() || fault.Reclaims() != 0 || report.Counts.Reclaimed != 0 || report.Counts.CleanupPending != 1 {
		t.Fatalf("uncertain retirement was reclaimed in the same apply: %+v (reclaim calls %d)", report.Counts, fault.Reclaims())
	}
	if len(report.Faults) != 1 || report.Faults[0].TaskID != id || report.Faults[0].ReasonCode != "durability_uncertain" {
		t.Fatalf("uncertain retirement fault = %+v", report.Faults)
	}
	if _, err := os.Stat(filepath.Join(f.Root, ".retention", "trash", id, "task.json")); err != nil {
		t.Fatalf("retired tree lost before its retirement was proven: %v", err)
	}
	rerun := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if !rerun.Complete || rerun.Counts.Reclaimed != 1 || rerun.Counts.CleanupPending != 0 {
		t.Fatalf("rerun = %+v", rerun.Counts)
	}
	f.RequireRetired(t, id, true)
}

// A retirement conflict is a verdict about the evidence. Joined to a failed
// proof it is unproven, so the fault reports the proof failure and a later
// run repeats the proof instead of preserving the task for inspection.
func TestPruneFaultCodeNamesNoConflictOverAFailedProof(t *testing.T) {
	conflict := fmt.Errorf("%w: task directory identity changed", taskretirement.ErrTaskRetirementConflict)
	if code := pruneFaultCode(conflict); code != "retirement_conflict" {
		t.Fatalf("proven conflict = %s, want retirement_conflict", code)
	}
	unproven := errors.Join(conflict, prooferr.ErrUncertainDurability)
	if code := pruneFaultCode(unproven); code != "durability_uncertain" {
		t.Fatalf("unproven conflict = %s, want durability_uncertain", code)
	}
}

// The aggregate error of a run with an uncertain retirement keeps that
// retirement's concrete cause and its uncertainty: it is never decided as an
// evidence fault. The public fact still names the first fault.
func TestTasksPruneAggregateKeepsUncertainRetirementCause(t *testing.T) {
	f := newPruneFixture(t)
	id := f.Task(t, true)
	fault := retirementfault.AfterRename(filepath.Join(f.Root, "tasks"))
	env := f.environment(nil)
	observe := env.observeQueue
	env.observeQueue = func(locked context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		store.SetFaultInjector(fault)
		return observe(locked, store)
	}
	result := f.prune(t, t.Context(), true, env)
	requirePruneReport(t, result, 1)
	if !errors.Is(result.err, prooferr.ErrUncertainDurability) || errors.Is(result.err, task.ErrEvidenceFault) ||
		errors.Is(result.err, taskfault.ErrIdentityMismatch) || errors.Is(result.err, taskretirement.ErrTaskRetirementConflict) ||
		!prooferr.AnyErrorNode(result.err, func(node error) bool { return node.Error() == "injected retirement rename barrier fault" }) {
		t.Fatalf("aggregate prune error = %v; want the uncertain retirement cause", result.err)
	}
	var fact *controlfact.ControlFactError
	if !errors.As(result.err, &fact) || fact.ResourceID != id || fact.ReasonCode != "durability_uncertain" || fact.NextAction != prunepolicy.NextReport {
		t.Fatalf("aggregate prune fact = %+v", fact)
	}
}

// An ordinary task fault, a later uncertain retirement and then a failed
// batch all reach the caller: the later run failure joins the accumulated
// task fault instead of replacing it, the first task stays the public fact,
// and no evidence class is fabricated beside the uncertainty.
func TestTasksPruneRunFailureKeepsAccumulatedTaskFaults(t *testing.T) {
	f := newPruneFixture(t)
	for range 3 {
		f.Task(t, true)
	}
	fault := retirementfault.RenameThenBarrier(filepath.Join(f.Root, "tasks"))
	env := f.environment(nil)
	env.batchTasks = 2
	observe := env.observeQueue
	env.observeQueue = func(locked context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		if fault.Failed() {
			return prunefacts.Queue{}, errors.New("injected later batch observation fault")
		}
		store.SetFaultInjector(fault)
		return observe(locked, store)
	}
	result := f.prune(t, t.Context(), true, env)
	report := requirePruneReport(t, result, 1)
	if !errors.Is(result.err, prooferr.ErrUncertainDurability) || errors.Is(result.err, task.ErrEvidenceFault) ||
		!pruneproof.NamesAll(result.err, "injected ordinary retirement rename fault", "injected retirement rename barrier fault", "injected later batch observation fault") {
		t.Fatalf("prune error = %v; want the ordinary fault, the uncertain retirement and the run failure, with no evidence class", result.err)
	}
	var fact *controlfact.ControlFactError
	if !errors.As(result.err, &fact) || fact.ResourceID != report.Faults[0].TaskID || fact.ReasonCode != "evidence_fault" || fact.NextAction != prunepolicy.NextReport || report.NextAction != prunepolicy.NextReport {
		t.Fatalf("prune fact = %+v faults = %+v next = %q; want the first ordinary task fault", fact, report.Faults, report.NextAction)
	}
	if report.Counts.Faulted != 2 || len(report.Faults) != 2 || report.Faults[1].ReasonCode != "durability_uncertain" {
		t.Fatalf("prune faults = %+v counts = %+v", report.Faults, report.Counts)
	}
}

// A trash entry whose retirement record cannot be read stays preserved, and
// the run reports the concrete read failure beside the stable pending reason.
func TestTasksPruneUnreadableRetirementRecordKeepsItsCause(t *testing.T) {
	f := newPruneFixture(t)
	id := f.Task(t, true)
	fault := retirementfault.AfterRename(filepath.Join(f.Root, "tasks"))
	env := f.environment(nil)
	observe := env.observeQueue
	env.observeQueue = func(locked context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		store.SetFaultInjector(fault)
		return observe(locked, store)
	}
	requirePruneReport(t, f.prune(t, t.Context(), true, env), 1)
	record := filepath.Join(f.Root, ".retention", "ids", id+".json")
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record, []byte("not a retirement record"), 0o600); err != nil {
		t.Fatal(err)
	}
	result := f.prune(t, t.Context(), true, f.environment(nil))
	report := requirePruneReport(t, result, 1)
	if len(report.Faults) != 1 || report.Faults[0].TaskID != id || report.Faults[0].ReasonCode != taskdir.ReclaimPendingRecordUnreadable || report.Counts.Reclaimed != 0 {
		t.Fatalf("unreadable record faults = %+v counts = %+v", report.Faults, report.Counts)
	}
	var syntax *json.SyntaxError
	if !errors.As(result.err, &syntax) {
		t.Fatalf("prune error = %v; want the record's decode failure", result.err)
	}
	if _, err := os.Stat(filepath.Join(f.Root, ".retention", "trash", id, "task.json")); err != nil {
		t.Fatalf("trash entry with an unreadable record was not preserved: %v", err)
	}
}

// A failed candidate proof before activation is as uncertain as a failed
// retirement proof, so the run deletes nothing: a later candidate may still
// activate retention and be retired, but it stays pending until a later
// apply proves its retirement again.
func TestTasksPruneDefersReclaimAfterAnUncertainCandidateProof(t *testing.T) {
	f := newPruneFixture(t)
	first, second := f.Task(t, true), f.Task(t, true)
	fault := retirementfault.Candidate(filepath.Join(f.Root, "tasks", first))
	env := f.environment(nil)
	observe := env.observeQueue
	env.observeQueue = func(locked context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		store.SetFaultInjector(fault)
		return observe(locked, store)
	}
	report := requirePruneReport(t, f.prune(t, t.Context(), true, env), 1)
	if fault.Reclaims() != 0 || report.Counts.Reclaimed != 0 || report.Counts.Retired != 1 || report.Counts.CleanupPending != 1 {
		t.Fatalf("a run with an uncertain candidate proof reclaimed: %+v (reclaim calls %d)", report.Counts, fault.Reclaims())
	}
	if len(report.Faults) != 1 || report.Faults[0].TaskID != first || report.Faults[0].ReasonCode != "durability_uncertain" {
		t.Fatalf("uncertain candidate fault = %+v", report.Faults)
	}
	f.RequireRetired(t, first, false)
	if _, err := os.Stat(filepath.Join(f.Root, ".retention", "trash", second, "task.json")); err != nil {
		t.Fatalf("the later retirement was not kept pending: %v", err)
	}
	rerun := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if !rerun.Complete || rerun.Counts.Retired != 1 || rerun.Counts.Reclaimed != 2 || rerun.Counts.CleanupPending != 0 {
		t.Fatalf("rerun = %+v", rerun.Counts)
	}
	f.RequireRetired(t, first, true)
	f.RequireRetired(t, second, true)
}

// A conflict found first and a later retirement whose proof failed: the
// conflict stays the first public fact, but it is not decided beside the
// uncertainty that the failed proof leaves.
func TestTasksPruneConflictThenUncertainRetirementDecidesNoConflict(t *testing.T) {
	f := newPruneFixture(t)
	first, _ := f.Task(t, true), f.Task(t, true)
	if err := f.Store.EnableTaskRetentionContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.Root, ".retention", "trash", first), 0o700); err != nil {
		t.Fatal(err)
	}
	fault := retirementfault.AfterRename(filepath.Join(f.Root, "tasks"))
	env := f.environment(nil)
	observe := env.observeQueue
	env.observeQueue = func(locked context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		store.SetFaultInjector(fault)
		return observe(locked, store)
	}
	result := f.prune(t, t.Context(), true, env)
	report := requirePruneReport(t, result, 1)
	if !fault.Failed() || len(report.Faults) != 2 || report.Faults[1].ReasonCode != "durability_uncertain" {
		t.Fatalf("prune faults = %+v; want the conflict, then the uncertain retirement", report.Faults)
	}
	pruneproof.RequireUncertain(t, result.err, first, "retirement_conflict", "retention trash entry already exists", "injected retirement rename barrier fault")
}

// An ordinary task fault and a later run failure of uncertain durability: the
// ordinary fault stays the first public fact with its native cause, but no
// evidence class is attached beside the uncertainty.
func TestTasksPruneOrdinaryFaultThenUncertainRunDecidesNoEvidenceFault(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a superuser reads an unreadable task record, so the ordinary fault cannot be raised natively")
	}
	f := newPruneFixture(t)
	first, _ := f.Task(t, true), f.Task(t, true)
	if err := os.Chmod(filepath.Join(f.Root, "tasks", first, "task.json"), 0); err != nil {
		t.Fatal(err)
	}
	fault := &retirementfault.ReclaimProof{}
	env := f.environment(nil)
	observe := env.observeQueue
	env.observeQueue = func(locked context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		store.SetFaultInjector(fault)
		return observe(locked, store)
	}
	// The first transition check gates the retirement batch; the next gates
	// reclamation, whose proof then fails.
	checks := 0
	pending := env.transitionPending
	env.transitionPending = func(store *taskdir.Store) (bool, error) {
		checks++
		fault.SetArmed(checks > 1)
		return pending(store)
	}
	result := f.prune(t, t.Context(), true, env)
	report := requirePruneReport(t, result, 1)
	if checks < 2 || report.Counts.Retired != 1 || report.Counts.Reclaimed != 0 || len(report.Faults) != 1 {
		t.Fatalf("prune counts = %+v faults = %+v after %d transition checks; want one ordinary fault and an unreclaimed retirement", report.Counts, report.Faults, checks)
	}
	pruneproof.RequireUncertain(t, result.err, first, "evidence_fault", "injected reclaim proof failure")
	if !errors.Is(result.err, fs.ErrPermission) {
		t.Fatalf("prune error = %v; lost the ordinary fault's native cause", result.err)
	}
}

// Exercise the final command response, including a mixed cause in one task.
func TestPruneDiagnosticKeepsACauseCarryingUncertainty(t *testing.T) {
	conflict := fmt.Errorf("%w: task directory identity changed", taskretirement.ErrTaskRetirementConflict)
	mixed := errors.Join(conflict, taskfault.ErrIdentityMismatch, prooferr.ErrUncertainDurability, task.ErrEvidenceFault, fs.ErrPermission)
	run := pruneRun{tally: retention.NewTally()}
	id := strings.Repeat("a", 32)
	run.recordFault(id, pruneFaultCode(mixed), mixed)
	response := controlresponse.New("tasks")
	response.TaskPrune = &taskprune.Response{}
	result := observedPrune(run.finish(t.Context(), response, nil))
	requirePruneReport(t, result, 1)
	pruneproof.RequireUncertain(t, result.err, id, "durability_uncertain", conflict.Error())
	if !errors.Is(result.err, fs.ErrPermission) {
		t.Fatalf("lost native cause: %v", result.err)
	}
}

func TestTasksPruneWrongRootThenUncertainRetirement(t *testing.T) {
	other := newPruneFixture(t)
	id := other.Task(t, true)
	requirePruneReport(t, other.prune(t, t.Context(), true, other.environment(nil)), 0)
	record, err := os.ReadFile(filepath.Join(other.Root, ".retention", "ids", id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	f := newPruneFixture(t)
	if f.Task(t, true) != id {
		t.Fatal("fixture needs the same task ID on distinct roots")
	}
	second := f.Task(t, true)
	if err = f.Store.EnableTaskRetentionContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.Root, ".retention", "ids", id+".json")
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, path, record)
	if _, err = f.Store.ReadTaskRetirementContext(t.Context(), id); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("foreign record = %v", err)
	}
	fault := retirementfault.AfterRename(filepath.Join(f.Root, "tasks"))
	env := f.environment(nil)
	observe := env.observeQueue
	env.observeQueue = func(ctx context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		store.SetFaultInjector(fault)
		return observe(ctx, store)
	}
	result := f.prune(t, t.Context(), true, env)
	report := requirePruneReport(t, result, 1)
	if !fault.Failed() || len(report.Faults) != 2 || report.Counts.Reclaimed != 0 {
		t.Fatalf("foreign record followed by uncertain rename = %+v", report)
	}
	pruneproof.RequireUncertain(t, result.err, id, "evidence_fault", taskfault.ErrIdentityMismatch.Error())
	requireInTrash(t, f, second)
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	rerun := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if rerun.Counts.Retired != 1 || rerun.Counts.Reclaimed != 2 {
		t.Fatalf("retry = %+v", rerun)
	}
}

// Hide the required lock during just one batch, restoring its exact inode
// before a later batch or retry.
func (f *pruneFixture) pruneWithMissingLock(t *testing.T, missingAt int, fault taskdir.FaultInjector) pruneObservation {
	t.Helper()
	lock := filepath.Join(f.Root, "task-namespace.lock")
	env := f.environment(nil)
	env.batchTasks = 1
	observe := env.observeQueue
	batch := 0
	env.observeQueue = func(ctx context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		batch++
		switch batch {
		case missingAt:
			if err := os.Rename(lock, lock+".held"); err != nil {
				return prunefacts.Queue{}, err
			}
		case missingAt + 1:
			if err := os.Rename(lock+".held", lock); err != nil {
				return prunefacts.Queue{}, err
			}
		}
		store.SetFaultInjector(fault)
		return observe(ctx, store)
	}
	result := f.prune(t, t.Context(), true, env)
	if batch == missingAt {
		if err := os.Rename(lock+".held", lock); err != nil {
			t.Fatal(err)
		}
	}
	if batch != 2 {
		t.Fatalf("expected two retirement batches, got %d: %v", batch, result.err)
	}
	return result
}

func TestTasksPruneKeepsNativeNamespaceFaultBesideFailedProof(t *testing.T) {
	for name, tc := range map[string]struct {
		missingAt   int
		firstReason string
	}{
		"lock first":  {1, "evidence_fault"},
		"proof first": {2, "durability_uncertain"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPruneFixture(t)
			first := f.Task(t, true)
			f.Task(t, true)
			if err := f.Store.EnableConnectorContext(t.Context(), true); err != nil {
				t.Fatal(err)
			}
			if err := f.Store.EnableTaskRetentionContext(t.Context()); err != nil {
				t.Fatal(err)
			}
			fault := retirementfault.AfterRename(filepath.Join(f.Root, "tasks"))
			result := f.pruneWithMissingLock(t, tc.missingAt, fault)
			report := requirePruneReport(t, result, 1)
			if !fault.Failed() || len(report.Faults) != 2 || report.Counts.Reclaimed != 0 {
				t.Fatalf("lock missing at %d: report = %+v, err = %v", tc.missingAt, report, result.err)
			}
			pruneproof.RequireUncertain(t, result.err, first, tc.firstReason, "required namespace mutation lock")
			if !errors.Is(result.err, fs.ErrNotExist) {
				t.Fatalf("lost the missing namespace lock cause: %v", result.err)
			}
			rerun := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
			if rerun.Counts.Retired != 1 || rerun.Counts.Reclaimed != 2 {
				t.Fatalf("retry = %+v", rerun)
			}
		})
	}
}

func TestTasksPruneUnsafeTrashFailsProofAndPendingCount(t *testing.T) {
	f := newPruneFixture(t)
	id := f.Task(t, true)
	trash := filepath.Join(f.Root, ".retention", "trash")
	fault := retirementfault.UnsafeDirectory(trash)
	env := f.environment(nil)
	observe := env.observeQueue
	env.observeQueue = func(ctx context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		store.SetFaultInjector(fault)
		return observe(ctx, store)
	}
	result := f.prune(t, t.Context(), true, env)
	report := requirePruneReport(t, result, 1)
	if !fault.Failed() || report.Complete || report.Counts.Reclaimed != 0 || fault.Reclaims() != 0 {
		t.Fatalf("unsafe trash = %+v", report)
	}
	requireInTrash(t, f, id)
	pruneproof.RequireUncertain(t, result.err, id, "durability_uncertain", "unsafe owner or mode")
	if err := os.Chmod(trash, 0o700); err != nil {
		t.Fatal(err)
	}
	rerun := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if rerun.Counts.Retired != 0 || rerun.Counts.Reclaimed != 1 {
		t.Fatalf("retry = %+v", rerun)
	}
}

func TestTasksPrunePreviewContinuesAfterSizeFault(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires a uid that cannot walk a mode-zero directory")
	}
	f := newPruneFixture(t)
	first := f.Task(t, true)
	second := f.Task(t, true)
	path := filepath.Join(f.Root, "tasks", first, "inaccessible")
	if err := os.Mkdir(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(path, 0o700); err != nil {
			t.Error(err)
		}
	})
	secondBytes, err := f.Store.TaskLogicalBytesContext(t.Context(), second)
	if err != nil || secondBytes <= 0 {
		t.Fatalf("second task bytes = %d, %v", secondBytes, err)
	}
	result := f.prune(t, t.Context(), false, f.environment(nil))
	report := requirePruneReport(t, result, 1)
	if !errors.Is(result.err, fs.ErrPermission) || len(report.Faults) != 1 || report.Faults[0].ReasonCode != "size_unreadable" ||
		!report.Complete || report.Counts.Examined != 2 || report.Counts.Eligible != 2 || report.Bytes.LogicalCandidates != secondBytes {
		t.Fatalf("preview after size fault = %+v, %v", report, result.err)
	}
}

// An interrupted earlier retirement leaves a valid record alongside the task.
// Observing it normally reports pending cleanup. A failed release of the
// assessment's maintenance lease must reach the caller instead.
func TestTasksPrunePendingRetirementKeepsAssessmentReleaseFault(t *testing.T) {
	f := newPruneFixture(t)
	id := f.Task(t, true)
	env := f.environment(nil)
	observe := env.observeQueue
	env.observeQueue = func(ctx context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		store.SetFaultInjector(retirementfault.RenameThenBarrier(""))
		return observe(ctx, store)
	}
	requirePruneReport(t, f.prune(t, t.Context(), true, env), 1)
	fault := &lockfault.Unlock{Path: filepath.Join(f.Root, ".maintenance.lock"), Failure: fs.ErrPermission}
	f.Store.SetFaultInjector(fault)
	var owner *taskdir.ConnectorMaintenanceCleanupError
	t.Cleanup(func() {
		f.Store.SetFaultInjector(nil)
		if owner != nil {
			if err := owner.Release(); err != nil {
				t.Error(err)
			}
		}
	})
	run := pruneRun{store: f.Store, tally: retention.NewTally()}
	decision, err := f.Store.AssessTaskRetirementContext(t.Context(), id, f.Clock, prunefacts.NewGuard(run.store, prunefacts.Queue{}, run.schedule))
	if !errors.As(err, &owner) || !errors.Is(err, taskretirement.ErrTaskPruned) || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("assessment over recorded retirement = %v", err)
	}
	stop, cause := run.recordAssessment(t.Context(), id, decision, err)
	response := controlresponse.New("tasks")
	response.TaskPrune = &taskprune.Response{}
	result := observedPrune(run.finish(t.Context(), response, cause))
	report := requirePruneReport(t, result, 1)
	var retained *taskdir.ConnectorMaintenanceCleanupError
	if !stop || report.Complete || !errors.As(result.err, &retained) || retained != owner || !errors.Is(result.err, fs.ErrPermission) {
		t.Fatalf("lost pending assessment cleanup: %+v, %v", report, result.err)
	}
	if err = retained.Release(); err != nil {
		t.Fatal(err)
	}
	rerun := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if rerun.Counts.Reclaimed != 1 {
		t.Fatalf("retry = %+v", rerun)
	}
}

// An interruption after an uncertain retirement does not hide it: the run
// still reports interrupted, but exits with the accumulated fault, its
// uncertainty and the first task's fact instead of as clean partial progress.
func TestTasksPruneInterruptionKeepsAccumulatedUncertainty(t *testing.T) {
	f := newPruneFixture(t)
	first, second := f.Task(t, true), f.Task(t, true)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fault := retirementfault.CancelAfterBarrier(filepath.Join(f.Root, "tasks"), cancel)
	env := f.environment(nil)
	observe := env.observeQueue
	env.observeQueue = func(locked context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		store.SetFaultInjector(fault)
		return observe(locked, store)
	}
	result := f.prune(t, ctx, true, env)
	report := requirePruneReport(t, result, 1)
	if !report.Interrupted || report.Complete || report.NextAction != prunepolicy.NextReport || report.Counts.CleanupPending != 1 {
		t.Fatalf("interrupted uncertain prune = %+v; want interrupted, incomplete, reporting the fault with the pending retirement counted", report)
	}
	if !errors.Is(result.err, prooferr.ErrUncertainDurability) || errors.Is(result.err, task.ErrEvidenceFault) {
		t.Fatalf("interrupted uncertain prune error = %v; want the uncertain retirement", result.err)
	}
	var fact *controlfact.ControlFactError
	if !errors.As(result.err, &fact) || fact.ResourceID != first || fact.ReasonCode != "durability_uncertain" {
		t.Fatalf("interrupted uncertain prune fact = %+v; want task %s", fact, first)
	}
	f.RequireRetired(t, second, false)
}

// An ordinary task fault and then a retention activation whose root barrier
// failed: the ordinary fault stays the first public fact with its native
// cause, but no evidence class is attached beside the run's uncertainty.
func TestTasksPruneOrdinaryFaultThenUncertainActivationDecidesNoEvidenceFault(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a superuser reads an unreadable task record, so the ordinary fault cannot be raised natively")
	}
	f := newPruneFixture(t)
	first, second := f.Task(t, true), f.Task(t, true)
	if err := os.Chmod(filepath.Join(f.Root, "tasks", first, "task.json"), 0); err != nil {
		t.Fatal(err)
	}
	env := f.environment(nil)
	observe := env.observeQueue
	env.observeQueue = func(locked context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		store.SetFaultInjector(retirementfault.Activation(f.Root))
		return observe(locked, store)
	}
	result := f.prune(t, t.Context(), true, env)
	report := requirePruneReport(t, result, 1)
	if report.Counts.Retired != 0 || len(report.Faults) != 1 {
		t.Fatalf("prune counts = %+v faults = %+v; want one ordinary fault and nothing retired", report.Counts, report.Faults)
	}
	pruneproof.RequireUncertain(t, result.err, first, "evidence_fault", "injected root activation barrier fault")
	if !errors.Is(result.err, fs.ErrPermission) {
		t.Fatalf("prune error = %v; lost the ordinary fault's native cause", result.err)
	}
	f.RequireRetired(t, second, false)
}
