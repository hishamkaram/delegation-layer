package prunecommand

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/prunepolicy"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	taskprune "github.com/hishamkaram/delegation-layer/internal/app/prune"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
)

// transitionScript answers the transition gate per call: call n (from 1)
// reports pending when pendingFrom > 0 and n >= pendingFrom.
type transitionScript struct {
	pendingFrom int
	err         error
	calls       int
}

func (s *transitionScript) pending(*taskdir.Store) (bool, error) {
	s.calls++
	if s.err != nil {
		return false, s.err
	}
	return s.pendingFrom > 0 && s.calls >= s.pendingFrom, nil
}

func requireBlockedPrune(t *testing.T, report *taskprune.Response, reason string) {
	t.Helper()
	if report.ReasonCode != reason || report.NextAction != prunepolicy.NextRerun || report.Complete || report.Interrupted {
		t.Fatalf("blocked report = %+v, want reason %s", report, reason)
	}
}

func requireInTrash(t *testing.T, f *pruneFixture, id string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(f.Root, ".retention", "trash", id)); err != nil {
		t.Fatalf("retired task %s is not awaiting reclamation: %v", id, err)
	}
}

func TestTasksPruneApplyStopsWithoutMutationWhileTransitionPending(t *testing.T) {
	f := newPruneFixture(t)
	closed := []string{f.Task(t, true), f.Task(t, true)}
	rootRecord, err := os.ReadFile(filepath.Join(f.Root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	env := f.environment(nil)
	script := &transitionScript{pendingFrom: 1}
	env.transitionPending = script.pending
	report := requirePruneReport(t, f.prune(t, t.Context(), true, env), 3)
	requireBlockedPrune(t, report, pruneBlockedTransition)
	if report.Counts != (taskprune.Counts{}) || script.calls != 1 {
		t.Fatalf("pending gate mutated or examined: counts %+v, gate calls %d", report.Counts, script.calls)
	}
	after, err := os.ReadFile(filepath.Join(f.Root, "root.json"))
	if err != nil || string(after) != string(rootRecord) {
		t.Fatalf("pending gate activated retention: %v", err)
	}
	for _, id := range closed {
		f.RequireRetired(t, id, false)
	}

	// Once the transition finishes, the same command completes the work.
	rerun := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if rerun.Counts.Retired != len(closed) || rerun.Counts.Reclaimed != len(closed) || rerun.ReasonCode != "" {
		t.Fatalf("rerun after transition = %+v", rerun)
	}
}

func TestTasksPruneApplyRechecksTheGateForEveryBatch(t *testing.T) {
	f := newPruneFixture(t)
	first, second := f.Task(t, true), f.Task(t, true)
	env := f.environment(nil)
	env.batchTasks = 1
	script := &transitionScript{pendingFrom: 2}
	env.transitionPending = script.pending
	report := requirePruneReport(t, f.prune(t, t.Context(), true, env), 3)
	requireBlockedPrune(t, report, pruneBlockedTransition)
	// Task IDs sort, so the first batch holds the first task only.
	if report.Counts.Retired != 1 || report.Counts.Examined != 1 || report.Counts.CleanupPending != 1 || report.Counts.Reclaimed != 0 {
		t.Fatalf("gate between batches: %+v", report.Counts)
	}
	f.RequireRetired(t, first, true)
	requireInTrash(t, f, first)
	f.RequireRetired(t, second, false)
}

func TestTasksPruneReclamationIsGatedLikeRetirement(t *testing.T) {
	f := newPruneFixture(t)
	closed := []string{f.Task(t, true), f.Task(t, true)}
	env := f.environment(nil)
	// Call 1 is the single retirement batch; call 2 opens reclamation.
	script := &transitionScript{pendingFrom: 2}
	env.transitionPending = script.pending
	report := requirePruneReport(t, f.prune(t, t.Context(), true, env), 3)
	requireBlockedPrune(t, report, pruneBlockedTransition)
	if report.Counts.Retired != len(closed) || report.Counts.Reclaimed != 0 || report.Counts.CleanupPending != len(closed) || script.calls != 2 {
		t.Fatalf("gated reclamation: counts %+v, gate calls %d", report.Counts, script.calls)
	}
	for _, id := range closed {
		requireInTrash(t, f, id)
	}
	rerun := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if rerun.Counts.Reclaimed != len(closed) || rerun.Counts.CleanupPending != 0 {
		t.Fatalf("rerun reclamation = %+v", rerun.Counts)
	}
}

func TestTasksPruneUnreadableTransitionRecordsStopForInspection(t *testing.T) {
	f := newPruneFixture(t)
	closed := f.Task(t, true)
	env := f.environment(nil)
	env.transitionPending = (&transitionScript{err: errors.New("injected unreadable record")}).pending
	result := f.prune(t, t.Context(), true, env)
	report := requirePruneReport(t, result, 1)
	fact := result.response.ControlFact
	if fact == nil || fact.ReasonCode != "runtime_transition_unobserved" || fact.NextAction != prunepolicy.NextReport || report.NextAction != prunepolicy.NextReport || report.Complete {
		t.Fatalf("unreadable gate: fact=%+v report=%+v", fact, report)
	}
	f.RequireRetired(t, closed, false)
}

// TestTasksPruneReadsThePersistedTransitionRecords drives the production
// gate: a bootstrap record blocks apply, and a malformed record is a fault
// even when another record is pending.
func TestTasksPruneReadsThePersistedTransitionRecords(t *testing.T) {
	pending := fmt.Sprintf(`{"schema_version":%d}`, task.SchemaVersion)
	for name, tc := range map[string]struct {
		records map[string]string
		code    int
	}{
		"pending bootstrap": {records: map[string]string{"bootstrap.pending": pending}, code: 3},
		"malformed record":  {records: map[string]string{"bootstrap.pending": "{"}, code: 1},
		"pending bootstrap with malformed publication": {
			records: map[string]string{"bootstrap.pending": pending, "identity.pending.json": "{"}, code: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPruneFixture(t)
			closed := f.Task(t, true)
			for record, content := range tc.records {
				testfile.Write(t, filepath.Join(f.Root, ".supervisor", record), []byte(content))
			}
			report := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), tc.code)
			if tc.code == 3 {
				requireBlockedPrune(t, report, pruneBlockedTransition)
			}
			f.RequireRetired(t, closed, false)
			// Preview stays passive and never consults the gate.
			preview := requirePruneReport(t, f.prune(t, t.Context(), false, f.environment(nil)), 0)
			if preview.Counts.Eligible != 1 || preview.ReasonCode != "" {
				t.Fatalf("preview under a transition record = %+v", preview)
			}
		})
	}
}

func TestTasksPruneRequiredBootstrapLeaseBlocksOnlyWhenRequested(t *testing.T) {
	f := newPruneFixture(t)
	closed := f.Task(t, true)
	if err := os.Remove(filepath.Join(f.Root, ".supervisor", "bootstrap.lock")); err != nil {
		t.Fatal(err)
	}
	automatic := f.environment(nil).Automatic(f.Root, f.Store.PinRootContext, time.Hour, fixtureRegistry)
	required := requirePruneReport(t, observedPrune(automatic(t.Context(), allowApply)), 3)
	requireBlockedPrune(t, required, pruneBlockedNoBootstrap)
	if required.Counts != (taskprune.Counts{}) {
		t.Fatalf("lease-less automatic apply examined tasks: %+v", required.Counts)
	}
	// The manual command keeps its lock-free fallback.
	manual := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if manual.ReasonCode != "" || manual.Counts.Examined != 1 {
		t.Fatalf("manual lease-less apply = %+v", manual)
	}
	f.RequireRetired(t, closed, false)
}

func TestTasksPruneHumanOutputNamesTheBlockedReason(t *testing.T) {
	var output strings.Builder
	taskprune.WriteHuman(&output, &taskprune.Response{Mode: pruneModeApply, ReasonCode: pruneBlockedTransition, NextAction: prunepolicy.NextRerun})
	if line := output.String(); !strings.Contains(line, " reason_code=runtime_transition_pending next_action=rerun_prune\n") {
		t.Fatalf("human output = %q", line)
	}
}

// TestTasksPruneReclaimsEveryRetiredTaskAcrossBatches gives each batch room
// for one task, so retirement and reclamation each need one batch per task and
// the run completes only if reclamation continues until no entry remains.
func TestTasksPruneReclaimsEveryRetiredTaskAcrossBatches(t *testing.T) {
	f := newPruneFixture(t)
	closed := []string{f.Task(t, true), f.Task(t, true), f.Task(t, true)}
	env := f.environment(nil)
	env.batchTasks = 1
	script := &transitionScript{}
	env.transitionPending = script.pending
	report := requirePruneReport(t, f.prune(t, t.Context(), true, env), 0)
	if !report.Complete || report.Counts.Retired != 3 || report.Counts.Reclaimed != 3 || report.Counts.CleanupPending != 0 {
		t.Fatalf("batched apply = %+v", report)
	}
	// One retire batch and one reclaim batch per task, each gated.
	if script.calls < 2*len(closed) {
		t.Fatalf("gate checked %d batches, want at least %d", script.calls, 2*len(closed))
	}
	for _, id := range closed {
		if _, err := os.Lstat(filepath.Join(f.Root, ".retention", "trash", id)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("task %s still in trash: %v", id, err)
		}
	}
}

// TestTasksPruneDefersReclamationWhileTheNamespaceIsBusy takes the namespace
// mutation lease from another handle as the first reclaim batch starts. The
// run completes with the retired directory left as busy cleanup, and a later
// apply removes it.
func TestTasksPruneDefersReclamationWhileTheNamespaceIsBusy(t *testing.T) {
	f := newPruneFixture(t)
	closed := f.Task(t, true)
	// Namespace mutation leases exist only on a root with that feature.
	if err := f.Store.EnableConnectorContext(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	lease, err := filelease.OpenLockFile(filepath.Join(f.Root, "task-namespace.lock"), filelease.LockLevelNone)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	env := f.environment(nil)
	calls := 0
	env.transitionPending = func(*taskdir.Store) (bool, error) {
		// Call 1 starts the retire batch; call 2 starts reclamation.
		if calls++; calls == 2 {
			return false, lease.LockEXNonblockingContext(t.Context())
		}
		return false, nil
	}
	report := requirePruneReport(t, f.prune(t, t.Context(), true, env), 0)
	if !report.Complete || report.Counts.Retired != 1 || report.Counts.Reclaimed != 0 || report.Counts.CleanupPending != 1 || report.CleanupPending[taskdir.ReclaimPendingBusy] != 1 || report.Counts.Faulted != 0 {
		t.Fatalf("busy reclamation = %+v", report)
	}
	requireInTrash(t, f, closed)
	if err = lease.Unlock(); err != nil {
		t.Fatal(err)
	}
	again := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if again.Counts.Reclaimed != 1 || again.Counts.CleanupPending != 0 {
		t.Fatalf("later apply = %+v", again)
	}
}
