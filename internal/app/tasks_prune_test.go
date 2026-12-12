package app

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

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/retention"
	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// pruneFixture is a temporary state root with a published bootstrap lock, so
// the supervisor queue is observed through the injected snapshot.
type pruneFixture struct {
	store *taskdir.Store
	root  string
	jobs  []pueue.Job
	// clock is the fixed invocation time; every fixture task closed before it.
	clock time.Time
}

func newPruneFixture(t *testing.T) *pruneFixture {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	supervisorDir := filepath.Join(store.Root, ".supervisor")
	if err = os.MkdirAll(supervisorDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeAppTestFile(t, filepath.Join(supervisorDir, "bootstrap.lock"), nil)
	return &pruneFixture{store: store, root: store.Root, clock: time.Now().UTC().Add(48 * time.Hour)}
}

// task creates a private-supervisor task; neverStarted fences it closed.
func (f *pruneFixture) task(t *testing.T, neverStarted bool) string {
	t.Helper()
	id := strings.Repeat(fmt.Sprintf("%x", len(f.taskIDs(t))+1), 32)[:32]
	td, _ := newAppTaskInStoreWithSupervisorConfig(t, f.store, id, false, nil, pueue.PrivateConfigPath(f.root))
	if neverStarted {
		proven, _, err := td.FenceUnlaunchedTaskContext(t.Context())
		if err != nil || !proven {
			t.Fatalf("never-started fixture: proven=%t err=%v", proven, err)
		}
	}
	if err := td.Close(); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *pruneFixture) taskIDs(t *testing.T) []string {
	t.Helper()
	ids, err := f.store.TaskIDs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func (f *pruneFixture) queueRow(id string) {
	label := "delegate:" + f.store.RootID + ":" + id
	f.jobs = append(f.jobs, pueue.Job{ID: int64(len(f.jobs)), Label: &label, State: pueue.StateEnded})
}

func (f *pruneFixture) environment(observed *atomic.Int32) pruneEnvironment {
	return pruneEnvironment{
		now: func() time.Time { return f.clock },
		observeQueue: func(context.Context, *taskdir.Store) (pruneQueue, error) {
			if observed != nil {
				observed.Add(1)
			}
			return pruneQueueFromJobs(f.store.RootID, f.jobs), nil
		},
		transitionPending: privatePruneTransitionPending,
		batchTasks:        pruneBatchTasks,
		batchDuration:     pruneBatchDuration,
	}
}

func pruneArguments(root string, apply bool) Arguments {
	return Arguments{Command: "tasks", TasksAction: "prune", Root: root, PruneOlderThan: "1h", pruneAge: time.Hour, PruneApply: apply}
}

func (f *pruneFixture) prune(t *testing.T, ctx context.Context, apply bool, env pruneEnvironment) commandResult {
	t.Helper()
	return pruneTasksContext(ctx, pruneArguments(f.root, apply), Dependencies{}, env)
}

func requirePruneReport(t *testing.T, result commandResult, code int) *TaskPruneResponse {
	t.Helper()
	report := result.response.TaskPrune
	if result.code != code || report == nil {
		t.Fatalf("prune code=%d want %d err=%v report=%+v", result.code, code, result.err, report)
	}
	return report
}

func requireTaskRetired(t *testing.T, f *pruneFixture, id string, retired bool) {
	t.Helper()
	_, statErr := os.Lstat(filepath.Join(f.root, "tasks", id))
	record, err := f.store.ReadTaskRetirementContext(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if retired && (!errors.Is(statErr, fs.ErrNotExist) || record == nil) {
		t.Fatalf("task %s not retired: stat=%v record=%+v", id, statErr, record)
	}
	if !retired && (statErr != nil || record != nil) {
		t.Fatalf("refused task %s changed: stat=%v record=%+v", id, statErr, record)
	}
}

func TestTasksPruneArgumentValidation(t *testing.T) {
	for name, argv := range map[string][]string{
		"missing age":     {"tasks", "prune"},
		"zero age":        {"tasks", "prune", "--older-than", "0d"},
		"negative age":    {"tasks", "prune", "--older-than", "-3d"},
		"fractional age":  {"tasks", "prune", "--older-than", "1.5d"},
		"compound age":    {"tasks", "prune", "--older-than", "1h30m"},
		"seconds unit":    {"tasks", "prune", "--older-than", "90s"},
		"unknown flag":    {"tasks", "prune", "--older-than", "3d", "--force"},
		"positional":      {"tasks", "prune", "--older-than", "3d", "extra"},
		"runner override": {"tasks", "prune", "--older-than", "3d", "--runner", "/bin/true"},
		"missing action":  {"tasks"},
	} {
		if _, err := ParseArguments(argv); err == nil {
			t.Errorf("%s: %v was accepted", name, argv)
		}
	}
	parsed, err := ParseArguments([]string{"tasks", "prune", "--older-than", "30d", "--apply", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Command != "tasks" || parsed.TasksAction != "prune" || !parsed.PruneApply || !parsed.JSON || parsed.pruneAge != 30*24*time.Hour {
		t.Fatalf("parsed prune arguments = %+v", parsed)
	}
	if text, err := HelpText([]string{"tasks", "prune"}); err != nil || !strings.Contains(text, "--older-than") || !strings.Contains(text, "--apply") {
		t.Fatalf("prune help: %v\n%s", err, text)
	}
}

func TestTasksPrunePreviewIsPassive(t *testing.T) {
	f := newPruneFixture(t)
	closed := []string{f.task(t, true), f.task(t, true)}
	open := f.task(t, false)
	before := snapshotMaintenanceStatusRoot(t, f.root)
	report := requirePruneReport(t, f.prune(t, t.Context(), false, f.environment(nil)), 0)
	if !reflect.DeepEqual(before, snapshotMaintenanceStatusRoot(t, f.root)) {
		t.Fatal("preview changed the state root")
	}
	want := TaskPruneCounts{Examined: 3, Eligible: 2, Refused: 1}
	if report.Mode != pruneModePreview || !report.Complete || report.Counts != want || report.Refusals[string(retention.ReasonClosureUnproven)] != 1 {
		t.Fatalf("preview report = %+v", report)
	}
	if report.Bytes.LogicalCandidates <= 0 || report.Bytes.LogicalRetired != 0 {
		t.Fatalf("preview bytes = %+v", report.Bytes)
	}
	if report.ScheduleObservation != pruneOwnerAbsent || report.QueueObservation != pruneOwnerObserved {
		t.Fatalf("owner observations = %s/%s", report.QueueObservation, report.ScheduleObservation)
	}
	for _, id := range append(closed, open) {
		requireTaskRetired(t, f, id, false)
	}
}

func TestTasksPrunePreviewOfAbsentRootCreatesNothing(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "missing")
	for _, apply := range []bool{false, true} {
		result := pruneTasksContext(t.Context(), pruneArguments(root, apply), Dependencies{}, pruneEnvironment{now: time.Now})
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
	closed := []string{f.task(t, true), f.task(t, true), f.task(t, true)}
	open := f.task(t, false)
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
		requireTaskRetired(t, f, id, true)
	}
	requireTaskRetired(t, f, open, false)
	again := requirePruneReport(t, f.prune(t, t.Context(), true, env), 0)
	if again.Counts != (TaskPruneCounts{Examined: 1, Refused: 1}) {
		t.Fatalf("rerun changed more history: %+v", again.Counts)
	}
}

func TestTasksPruneApplyRefusesEachExternalFactThroughItsOwner(t *testing.T) {
	f := newPruneFixture(t)
	eligible := f.task(t, true)
	queued := f.task(t, true)
	f.queueRow(queued)
	registered := f.task(t, true)
	registry := filepath.Join(f.root, "workspace-registry")
	if err := os.MkdirAll(registry, 0o700); err != nil {
		t.Fatal(err)
	}
	writeAppTestFile(t, filepath.Join(registry, "task-"+registered+".json"), []byte("{}"))
	scheduled := f.task(t, true)
	armPruneOccurrence(t, f, scheduled)
	custody := f.task(t, false)
	placement := newCustodyTestPlacement(t)
	custodyTD, err := f.store.OpenTask(custody)
	if err != nil {
		t.Fatal(err)
	}
	registration := recordCustodyLifetime(t, custodyTD, placement, task.LifetimeTerminationCompleted)
	bindCustodyTestView(t, registration)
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
	if report.Counts.Retired != 1 || report.ScheduleObservation != pruneOwnerObserved {
		t.Fatalf("apply report = %+v", report)
	}
	requireTaskRetired(t, f, eligible, true)
	for _, id := range []string{queued, registered, scheduled, custody} {
		requireTaskRetired(t, f, id, false)
	}
	if !custodyTestPending(t, registration) {
		t.Fatal("prune released custody it only observes")
	}
}

func armPruneOccurrence(t *testing.T, f *pruneFixture, id string) {
	t.Helper()
	recordPruneOccurrences(t, f, pruneOccurrenceSpec{taskID: id})
}

// pruneOccurrenceSpec is one occurrence written through the scheduler store.
// An empty verdict records no cached result; an empty release kind leaves the
// occurrence as the schedule's active reservation.
type pruneOccurrenceSpec struct {
	taskID  string
	verdict string
	release contract.ReleaseKind
}

// recordPruneOccurrences claims one occurrence per spec, then records its result and release through the store's own API.
func recordPruneOccurrences(t *testing.T, f *pruneFixture, specs ...pruneOccurrenceSpec) {
	t.Helper()
	store, err := scheduler.OpenOrInitialize(t.Context(), f.store)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	results, ok := store.(contract.ReliabilityStore)
	if !ok {
		t.Fatal("scheduler store does not record results")
	}
	created := time.Now().UTC().Add(-time.Hour)
	for i, spec := range specs {
		// Each occurrence has its own schedule: a schedule holds one active
		// reservation at a time.
		armPruneSchedule(t, f, store, fmt.Sprintf("%032x", 0xc000+i), created, spec.taskID)
		settlePruneOccurrence(t, store, results, created.Add(time.Minute), spec)
	}
}

func armPruneSchedule(t *testing.T, f *pruneFixture, store contract.Store, scheduleID string, created time.Time, taskID string) {
	t.Helper()
	definition := contract.Definition{DefinitionHeader: contract.DefinitionHeader{
		ScheduleID: scheduleID, CreatedAt: created, Cron: "* * * * *", Timezone: "UTC",
		Request: contract.Request{Auto: true, CanonicalCwd: f.root},
	}, Brief: []byte("brief")}
	if err := store.CreateSchedule(t.Context(), definition); err != nil {
		t.Fatal(err)
	}
	due := created.Add(time.Minute)
	if _, err := store.ClaimAndArm(t.Context(), contract.Claim{ScheduleID: scheduleID, ExpectedCursor: created, Due: due, TaskID: taskID, ArmedAt: due}); err != nil {
		t.Fatal(err)
	}
}

// settlePruneOccurrence records the spec's cached result and release.
func settlePruneOccurrence(t *testing.T, store contract.Store, results contract.ReliabilityStore, due time.Time, spec pruneOccurrenceSpec) {
	t.Helper()
	if spec.verdict != "" {
		result := contract.ResultFact{TaskID: spec.taskID, ObservedAt: due.Add(time.Second), Verdict: spec.verdict}
		if spec.verdict == "committed" || spec.verdict == "rejected" {
			result.OutcomeSHA256 = strings.Repeat("a", 64)
		}
		if err := results.RecordResult(t.Context(), result); err != nil {
			t.Fatalf("record %s result: %v", spec.verdict, err)
		}
	}
	if spec.release == "" {
		return
	}
	release := contract.Release{ReleasedAt: due.Add(2 * time.Second), Kind: spec.release, Ref: strings.Repeat("b", 64)}
	if spec.release == contract.ReleaseNotCreated {
		release.Ref = "admission_refused"
	}
	if err := store.Release(t.Context(), contract.OccurrenceRelease{TaskID: spec.taskID, Release: release}); err != nil {
		t.Fatalf("release %s: %v", spec.taskID, err)
	}
}

// TestPruneOccurrenceScheduleAcceptsOnlyReleasedFinalResults reads each
// occurrence back from the scheduler owner. The scheduler rule: unknown,
// closed_without_outcome and active occurrences stay pinned.
func TestPruneOccurrenceScheduleAcceptsOnlyReleasedFinalResults(t *testing.T) {
	f := newPruneFixture(t)
	cases := []struct {
		name string
		spec pruneOccurrenceSpec
		want retention.Schedule
	}{
		{"active", pruneOccurrenceSpec{}, retention.ScheduleUnresolved},
		{"armed with a final result", pruneOccurrenceSpec{verdict: "committed"}, retention.ScheduleUnresolved},
		{"released without a result", pruneOccurrenceSpec{release: contract.ReleaseClosed}, retention.ScheduleUnresolved},
		{"released unknown", pruneOccurrenceSpec{verdict: "unknown", release: contract.ReleaseClosed}, retention.ScheduleUnresolved},
		{"released closed_without_outcome", pruneOccurrenceSpec{verdict: "closed_without_outcome", release: contract.ReleaseClosed}, retention.ScheduleUnresolved},
		{"released committed", pruneOccurrenceSpec{verdict: "committed", release: contract.ReleaseClosed}, retention.ScheduleReleasedFinal},
		{"released rejected", pruneOccurrenceSpec{verdict: "rejected", release: contract.ReleaseClosed}, retention.ScheduleReleasedFinal},
		{"released not_created", pruneOccurrenceSpec{verdict: "not_created", release: contract.ReleaseNotCreated}, retention.ScheduleReleasedFinal},
	}
	specs := make([]pruneOccurrenceSpec, len(cases))
	for i := range cases {
		cases[i].spec.taskID = fmt.Sprintf("%032x", i+1)
		specs[i] = cases[i].spec
	}
	recordPruneOccurrences(t, f, specs...)
	reader, err := scheduler.OpenOrInitialize(t.Context(), f.store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			occurrence, err := reader.GetOccurrence(t.Context(), tc.spec.taskID)
			if err != nil {
				t.Fatal(err)
			}
			if got := occurrenceSchedule(occurrence); got != tc.want {
				t.Fatalf("occurrenceSchedule(%+v) = %v, want %v", occurrence, got, tc.want)
			}
		})
	}
}

func TestTasksPruneApplyRetiresOnlyReleasedFinalOccurrences(t *testing.T) {
	f := newPruneFixture(t)
	final := f.task(t, true)
	unresolved := f.task(t, true)
	recordPruneOccurrences(t, f,
		pruneOccurrenceSpec{taskID: final, verdict: "committed", release: contract.ReleaseClosed},
		pruneOccurrenceSpec{taskID: unresolved, verdict: "closed_without_outcome", release: contract.ReleaseClosed},
	)
	report := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if report.Counts.Retired != 1 || report.Refusals[string(retention.ReasonScheduleUnresolved)] != 1 || report.ScheduleObservation != pruneOwnerObserved {
		t.Fatalf("apply report = %+v", report)
	}
	requireTaskRetired(t, f, final, true)
	requireTaskRetired(t, f, unresolved, false)
}

func TestTasksPruneWithoutObservableQueueRefusesAndLeavesRootUnmarked(t *testing.T) {
	f := newPruneFixture(t)
	closed := f.task(t, true)
	if err := os.Remove(filepath.Join(f.root, ".supervisor", "bootstrap.lock")); err != nil {
		t.Fatal(err)
	}
	rootRecord, err := os.ReadFile(filepath.Join(f.root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	var observed atomic.Int32
	report := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(&observed)), 0)
	if observed.Load() != 0 || report.QueueObservation != pruneOwnerUnavailable || report.Refusals[string(retention.ReasonQueueUnobserved)] != 1 || report.Counts.Retired != 0 {
		t.Fatalf("unobservable queue report = %+v (observations %d)", report, observed.Load())
	}
	after, err := os.ReadFile(filepath.Join(f.root, "root.json"))
	if err != nil || !bytes.Equal(rootRecord, after) {
		t.Fatalf("apply without an eligible task changed root.json: %v", err)
	}
	requireTaskRetired(t, f, closed, false)
}

func TestTasksPruneInterruptionIsPartialAndRerunCompletes(t *testing.T) {
	f := newPruneFixture(t)
	closed := []string{f.task(t, true), f.task(t, true), f.task(t, true)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var batches atomic.Int32
	env := f.environment(&batches)
	observe := env.observeQueue
	env.observeQueue = func(locked context.Context, store *taskdir.Store) (pruneQueue, error) {
		queue, err := observe(locked, store)
		if batches.Load() == 2 {
			// The second batch is interrupted during its snapshot and
			// examines no task, so its failed snapshot is not reported.
			cancel()
			return pruneQueue{}, nil
		}
		return queue, err
	}
	env.batchTasks = 1
	requireInterruptedAfterFirstBatch(t, f.prune(t, ctx, true, env))
	requireTaskRetired(t, f, closed[0], true)
	requireTaskRetired(t, f, closed[1], false)
	rerun := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if !rerun.Complete || rerun.Counts.Retired != 2 || rerun.Counts.Reclaimed != 3 || rerun.Counts.CleanupPending != 0 {
		t.Fatalf("rerun = %+v", rerun)
	}
	for _, id := range closed {
		requireTaskRetired(t, f, id, true)
	}
}

// requireInterruptedAfterFirstBatch requires a clean partial result that
// retired one task, left it for reclamation and reports the examining batch's
// observed snapshot.
func requireInterruptedAfterFirstBatch(t *testing.T, partial commandResult) {
	t.Helper()
	report := requirePruneReport(t, partial, 3)
	if partial.err != nil || !report.Interrupted || report.Complete || report.NextAction != pruneNextRerun || report.Counts.Retired != 1 || report.Counts.Faulted != 0 || len(report.Faults) != 0 {
		t.Fatalf("interrupted apply = %+v err=%v", report, partial.err)
	}
	if report.Counts.Reclaimed != 0 || report.Counts.CleanupPending != 1 {
		t.Fatalf("interrupted apply must report its retired, unreclaimed task: %+v", report.Counts)
	}
	if report.QueueObservation != pruneOwnerObserved {
		t.Fatalf("queue_observation = %q, want the examining batch's %q", report.QueueObservation, pruneOwnerObserved)
	}
}

// TestTasksPruneReportsTheWeakestExaminingQueueSnapshot proves that an
// unobserved batch that examined a task decides the report in either order,
// so neither the first nor the last snapshot alone is reported.
func TestTasksPruneReportsTheWeakestExaminingQueueSnapshot(t *testing.T) {
	for _, unobservedBatch := range []int32{1, 2} {
		t.Run(fmt.Sprintf("unobserved batch %d", unobservedBatch), func(t *testing.T) {
			f := newPruneFixture(t)
			ids := []string{f.task(t, true), f.task(t, true)}
			var batches atomic.Int32
			env := f.environment(&batches)
			observe := env.observeQueue
			env.observeQueue = func(locked context.Context, store *taskdir.Store) (pruneQueue, error) {
				queue, err := observe(locked, store)
				if batches.Load() == unobservedBatch {
					return pruneQueue{}, nil
				}
				return queue, err
			}
			env.batchTasks = 1
			report := requirePruneReport(t, f.prune(t, t.Context(), true, env), 0)
			if report.QueueObservation != pruneOwnerUnavailable || report.Counts.Retired != 1 || report.Refusals[string(retention.ReasonQueueUnobserved)] != 1 {
				t.Fatalf("report = %+v", report)
			}
			for i, id := range ids {
				requireTaskRetired(t, f, id, int32(i+1) != unobservedBatch)
			}
		})
	}
}

// pruneReclaimFault fails the reclaim removal of the failAt-th trash entry.
type pruneReclaimFault struct {
	taskdir.BaseFaultInjector
	failAt int32
	calls  atomic.Int32
}

func (f *pruneReclaimFault) OnRetirementRename(string, string) error { return nil }
func (f *pruneReclaimFault) OnRetirementBarrier(string) error        { return nil }
func (f *pruneReclaimFault) OnRetirementReclaim(string) error {
	if f.calls.Add(1) == f.failAt {
		return errors.New("injected reclaim removal fault")
	}
	return nil
}

// TestTasksPruneReclaimFaultCountsEveryRemainingEntry proves that a reclaim
// stopped by a concrete fault still reports the failing and unvisited
// entries as cleanup_pending, and reports the fault.
func TestTasksPruneReclaimFaultCountsEveryRemainingEntry(t *testing.T) {
	f := newPruneFixture(t)
	for range 3 {
		f.task(t, true)
	}
	fault := &pruneReclaimFault{failAt: 2}
	env := f.environment(nil)
	observe := env.observeQueue
	env.observeQueue = func(locked context.Context, store *taskdir.Store) (pruneQueue, error) {
		// The command's own store is the one the reclaim pass uses.
		store.SetFaultInjector(fault)
		return observe(locked, store)
	}
	result := f.prune(t, t.Context(), true, env)
	report := requirePruneReport(t, result, 1)
	if result.err == nil || result.response.Error == "" || report.Complete || report.Interrupted || report.NextAction != pruneNextReport {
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

// prunePublicJSON is the public prune document decoded independently of the
// response types, so missing keys stay distinguishable from zero values.
type prunePublicJSON struct {
	SchemaVersion int    `json:"schema_version"`
	Command       string `json:"command"`
	Prune         *struct {
		Action   string         `json:"action"`
		Mode     string         `json:"mode"`
		Cutoff   string         `json:"cutoff"`
		Counts   map[string]int `json:"counts"`
		Refusals map[string]int `json:"refusals"`
		Bytes    map[string]int `json:"bytes"`
		Complete *bool          `json:"complete"`
	} `json:"prune"`
}

// runPruneCLI runs the public context entrypoint and requires its exit code.
func runPruneCLI(t *testing.T, ctx context.Context, args []string, wantCode int) (stdout, stderr []byte) {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := RunContext(ctx, args, &out, &errOut, Dependencies{}); code != wantCode {
		t.Fatalf("prune %v code=%d want %d stdout=%s stderr=%s", args, code, wantCode, out.String(), errOut.String())
	}
	return out.Bytes(), errOut.Bytes()
}

func decodePruneResponse(t *testing.T, stdout []byte) Response {
	t.Helper()
	var response Response
	if err := json.Unmarshal(stdout, &response); err != nil {
		t.Fatal(err)
	}
	if response.TaskPrune == nil {
		t.Fatalf("response has no prune report: %s", stdout)
	}
	return response
}

func requireJSONKeys(t *testing.T, object string, values map[string]int, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if _, ok := values[key]; !ok {
			t.Errorf("%s lacks %s", object, key)
		}
	}
}

func TestTasksPruneJSONShape(t *testing.T) {
	f := newPruneFixture(t)
	f.task(t, true)
	stdout, _ := runPruneCLI(t, t.Context(), []string{"tasks", "prune", "--root", f.root, "--older-than", "1h", "--json"}, 0)
	var decoded prunePublicJSON
	if err := json.Unmarshal(stdout, &decoded); err != nil {
		t.Fatal(err)
	}
	prune := decoded.Prune
	if decoded.SchemaVersion != OutputSchemaVersion || decoded.Command != "tasks" || prune == nil {
		t.Fatalf("JSON envelope = %s", stdout)
	}
	if prune.Action != "prune" || prune.Mode != "preview" || prune.Complete == nil || !*prune.Complete {
		t.Fatalf("JSON prune = %s", stdout)
	}
	if _, err := time.Parse(time.RFC3339Nano, prune.Cutoff); err != nil {
		t.Fatalf("cutoff %q: %v", prune.Cutoff, err)
	}
	requireJSONKeys(t, "counts", prune.Counts, "examined", "eligible", "retired", "reclaimed", "cleanup_pending", "refused")
	requireJSONKeys(t, "bytes", prune.Bytes, "logical_candidates", "logical_retired")
	// The task closed just now, and no private supervisor binding exists.
	if prune.Counts["examined"] != 1 || prune.Refusals["too_recent"]+prune.Refusals["queue_unobserved"] != 1 {
		t.Fatalf("JSON counts = %s", stdout)
	}
}

// TestTasksPruneCancelledInvocationIsCleanlyInterrupted drives the public
// context entrypoint that the CLI binds to SIGINT, SIGTERM and SIGHUP.
func TestTasksPruneCancelledInvocationIsCleanlyInterrupted(t *testing.T) {
	f := newPruneFixture(t)
	f.task(t, true)
	before := snapshotMaintenanceStatusRoot(t, f.root)
	args := []string{"tasks", "prune", "--root", f.root, "--older-than", "1h", "--apply", "--json"}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	stdout, stderr := runPruneCLI(t, cancelled, args, 3)
	requireCleanPruneInterruption(t, decodePruneResponse(t, stdout), stderr)
	if !reflect.DeepEqual(before, snapshotMaintenanceStatusRoot(t, f.root)) {
		t.Fatal("a prune cancelled before its first task changed the state root")
	}
	stdout, _ = runPruneCLI(t, t.Context(), args, 0)
	rerun := decodePruneResponse(t, stdout).TaskPrune
	if !rerun.Complete || rerun.Interrupted || rerun.Counts.Examined != 1 {
		t.Fatalf("rerun response = %s", stdout)
	}
}

// requireCleanPruneInterruption requires partial progress with no fault,
// error, control fact or diagnostic.
func requireCleanPruneInterruption(t *testing.T, response Response, stderr []byte) {
	t.Helper()
	report := response.TaskPrune
	if !report.Interrupted || report.Complete || report.NextAction != pruneNextRerun {
		t.Fatalf("cancelled prune report = %+v", report)
	}
	if response.Error != "" || response.ControlFact != nil || report.Counts.Faulted != 0 || len(stderr) != 0 {
		t.Fatalf("cancelled prune reported a fault: error=%q fact=%+v faulted=%d stderr=%s", response.Error, response.ControlFact, report.Counts.Faulted, stderr)
	}
}

// TestTasksPruneRetiresAClosedLifetimeThroughTheCustodyPort retires an
// executed task whose registration carries a custody placement. The guard
// reads its registration and closure proof while RetireTaskContext holds the
// task's admission, lifetime and run exclusions, so a self-blocking read would
// refuse it as owner_busy instead.
func TestTasksPruneRetiresAClosedLifetimeThroughTheCustodyPort(t *testing.T) {
	f := newPruneFixture(t)
	id := f.task(t, false)
	td, err := f.store.OpenTask(id)
	if err != nil {
		t.Fatal(err)
	}
	registration := recordCustodyLifetime(t, td, newCustodyTestPlacement(t), task.LifetimeTerminationCompleted)
	if err = td.Close(); err != nil {
		t.Fatal(err)
	}
	if custodyTestPending(t, registration) {
		t.Fatal("fixture custody is pending before prune")
	}
	report := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if report.Counts.Retired != 1 || report.Counts.Refused != 0 || report.Counts.Faulted != 0 {
		t.Fatalf("closed custody lifetime was not retired: %+v refusals=%v", report.Counts, report.Refusals)
	}
	requireTaskRetired(t, f, id, true)
}
