package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// retentionParityFixture builds the same history in a fresh root: two
// eligible never-started tasks, one with a queue row and one still open.
func retentionParityFixture(t *testing.T) (*pruneFixture, []string) {
	t.Helper()
	f := newPruneFixture(t)
	eligible := []string{f.task(t, true), f.task(t, true)}
	queued := f.task(t, true)
	f.queueRow(queued)
	f.task(t, false)
	return f, eligible
}

func retiredIDs(t *testing.T, f *pruneFixture) []string {
	t.Helper()
	var retired []string
	for _, id := range []string{strings.Repeat("1", 32), strings.Repeat("2", 32), strings.Repeat("3", 32), strings.Repeat("4", 32)} {
		record, err := f.store.ReadTaskRetirementContext(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if record != nil {
			retired = append(retired, id)
		}
	}
	return retired
}

// TestAutomaticRetentionRetiresExactlyWhatManualApplyRetires runs the
// manual command and the scheduler callback against identical roots.
func TestAutomaticRetentionRetiresExactlyWhatManualApplyRetires(t *testing.T) {
	manualRoot, eligible := retentionParityFixture(t)
	manual := requirePruneReport(t, manualRoot.prune(t, t.Context(), true, manualRoot.environment(nil)), 0)

	automaticRoot, _ := retentionParityFixture(t)
	args := Arguments{SchedulerRetentionOlderThan: "1h", schedulerRetentionAge: time.Hour}
	var summary strings.Builder
	config := schedulerRetentionWith(automaticRoot.root, args, Dependencies{}, automaticRoot.environment(nil), &summary)
	if config.OlderThan != "1h" || config.Run == nil {
		t.Fatalf("retention config = %+v", config)
	}
	run := config.Run(t.Context())

	if want := slices.Sorted(slices.Values(eligible)); !slices.Equal(retiredIDs(t, manualRoot), want) || !slices.Equal(retiredIDs(t, automaticRoot), want) {
		t.Fatalf("retired manual=%v automatic=%v want %v", retiredIDs(t, manualRoot), retiredIDs(t, automaticRoot), want)
	}
	if run.Outcome != host.RetentionCompleted || host.RetentionCounts(manual.Counts) != run.Counts || !maps.Equal(manual.Refusals, run.Refusals) {
		t.Fatalf("automatic run %+v differs from manual report %+v", run, manual)
	}
	if !strings.Contains(summary.String(), "task retention outcome=completed retired=2 ") {
		t.Fatalf("stderr summary = %q", summary.String())
	}
}

func TestSchedulerRetentionIsOffWithoutTheFlag(t *testing.T) {
	if config := schedulerRetention("/root", Arguments{}, Dependencies{}, &strings.Builder{}); config.Run != nil || config.OlderThan != "" {
		t.Fatalf("retention enabled without opt-in: %+v", config)
	}
}

func TestAutomaticRetentionClassifiesEachPruneResult(t *testing.T) {
	prune := func(code int, report TaskPruneResponse, fact *ControlFactResponse) commandResult {
		response := newResponse("tasks")
		response.TaskPrune, response.ControlFact = &report, fact
		return commandResult{response: response, code: code}
	}
	// The production shape: apply joins the activation fact with a nil
	// reclamation count, and the fact wraps the lock contention.
	busy := errors.Join(&task.ControlFactError{ResourceKind: "root", ReasonCode: "maintenance_busy", NextAction: pruneNextRerun, Cause: fmt.Errorf("maintenance lease: %w", task.ErrLockBusy)}, nil)
	busyFact := &ControlFactResponse{ReasonCode: "maintenance_busy", NextAction: pruneNextRerun}
	failedWith := func(err error, report TaskPruneResponse) commandResult {
		result := prune(1, report, busyFact)
		result.err = err
		return result
	}
	for name, tc := range map[string]struct {
		result             commandResult
		outcome            string
		reason, nextAction string
	}{
		"complete": {result: prune(0, TaskPruneResponse{Complete: true}, nil), outcome: host.RetentionCompleted},
		"transition pending": {
			result:  prune(3, TaskPruneResponse{ReasonCode: pruneBlockedTransition, NextAction: pruneNextRerun}, nil),
			outcome: host.RetentionSkipped, reason: pruneBlockedTransition, nextAction: pruneNextRerun,
		},
		"interrupted after a task fault": {
			result:  prune(3, TaskPruneResponse{Interrupted: true, NextAction: pruneNextRerun, Counts: TaskPruneCounts{Faulted: 1}, Faults: []TaskPruneFault{{TaskID: "t", ReasonCode: "evidence_fault"}}}, nil),
			outcome: host.RetentionFault, reason: "evidence_fault", nextAction: pruneNextReport,
		},
		"interrupted then a close failure": {
			result: func() commandResult {
				result := prune(1, TaskPruneResponse{Interrupted: true, NextAction: pruneNextRerun}, nil)
				result.err = errors.New("close store")
				return result
			}(),
			outcome: host.RetentionFault, reason: "retention_run_failed", nextAction: pruneNextReport,
		},
		"interrupted": {
			result:  prune(3, TaskPruneResponse{Interrupted: true, NextAction: pruneNextRerun}, nil),
			outcome: host.RetentionInterrupted, nextAction: pruneNextRerun,
		},
		// The report's generic action is stop_and_report; the owner's fact wins.
		"maintenance busy": {
			result:  failedWith(busy, TaskPruneResponse{NextAction: pruneNextReport}),
			outcome: host.RetentionSkipped, reason: "maintenance_busy", nextAction: pruneNextRerun,
		},
		// A close failure joined to the retryable fact must not be retried away.
		"maintenance busy joined with a close failure": {
			result:  failedWith(errors.Join(busy, errors.New("close store")), TaskPruneResponse{NextAction: pruneNextReport}),
			outcome: host.RetentionFault, reason: "maintenance_busy", nextAction: pruneNextReport,
		},
		"maintenance busy after a task fault": {
			result:  failedWith(busy, TaskPruneResponse{NextAction: pruneNextReport, Counts: TaskPruneCounts{Faulted: 1}}),
			outcome: host.RetentionFault, reason: "maintenance_busy", nextAction: pruneNextReport,
		},
		"evidence fault": {
			result:  prune(1, TaskPruneResponse{NextAction: pruneNextReport}, &ControlFactResponse{ReasonCode: "evidence_fault", NextAction: pruneNextReport}),
			outcome: host.RetentionFault, reason: "evidence_fault", nextAction: pruneNextReport,
		},
		"failure before a report": {
			result:  commandResult{response: newResponse("tasks"), code: 1, err: errors.New("root unreadable")},
			outcome: host.RetentionFault, reason: "retention_run_failed", nextAction: pruneNextReport,
		},
	} {
		t.Run(name, func(t *testing.T) {
			run := automaticRetentionRun(tc.result)
			if run.Outcome != tc.outcome || run.ReasonCode != tc.reason || run.NextAction != tc.nextAction {
				t.Fatalf("run = %+v, want outcome=%s reason=%s next=%s", run, tc.outcome, tc.reason, tc.nextAction)
			}
		})
	}
}

// TestAutomaticRetentionSkipsWhileAnotherOwnerHoldsMaintenance drives a real
// busy activation through the scheduler callback: another holder's shared
// maintenance lease makes the first retirement's activation busy.
func TestAutomaticRetentionSkipsWhileAnotherOwnerHoldsMaintenance(t *testing.T) {
	f := newPruneFixture(t)
	closed := f.task(t, true)
	lease, err := taskdir.OpenLockFile(filepath.Join(f.root, ".maintenance.lock"), taskdir.LockLevelMaintenance)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = lease.LockSH(context.Background()); err != nil {
		t.Fatal(err)
	}
	args := Arguments{SchedulerRetentionOlderThan: "1h", schedulerRetentionAge: time.Hour}
	config := schedulerRetentionWith(f.root, args, Dependencies{}, f.environment(nil), &strings.Builder{})
	if run := config.Run(t.Context()); run.Outcome != host.RetentionSkipped || run.ReasonCode != "maintenance_busy" || run.NextAction != pruneNextRerun || run.Counts.Retired != 0 {
		t.Fatalf("busy run = %+v", run)
	}
	requireTaskRetired(t, f, closed, false)
	if err = lease.Unlock(); err != nil {
		t.Fatal(err)
	}
	if run := config.Run(t.Context()); run.Outcome != host.RetentionCompleted || run.Counts.Retired != 1 {
		t.Fatalf("run after release = %+v", run)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("stderr closed") }

func TestAutomaticRetentionFaultsWhenItsSummaryCannotBeWritten(t *testing.T) {
	f := newPruneFixture(t)
	args := Arguments{SchedulerRetentionOlderThan: "1h", schedulerRetentionAge: time.Hour}
	run := schedulerRetentionWith(f.root, args, Dependencies{}, f.environment(nil), failingWriter{}).Run(t.Context())
	if run.Outcome != host.RetentionFault || run.ReasonCode != "retention_report_failed" || run.NextAction != pruneNextReport {
		t.Fatalf("unwritable summary = %+v", run)
	}
}

func TestAutomaticRetentionSkipsARootWithoutABootstrapLease(t *testing.T) {
	f := newPruneFixture(t)
	f.task(t, true)
	if err := os.Remove(filepath.Join(f.root, ".supervisor", "bootstrap.lock")); err != nil {
		t.Fatal(err)
	}
	args := Arguments{SchedulerRetentionOlderThan: "1h", schedulerRetentionAge: time.Hour}
	run := schedulerRetentionWith(f.root, args, Dependencies{}, f.environment(nil), &strings.Builder{}).Run(t.Context())
	if run.Outcome != host.RetentionSkipped || run.ReasonCode != pruneBlockedNoBootstrap || run.Counts.Examined != 0 {
		t.Fatalf("lease-less automatic run = %+v", run)
	}
}

func TestSchedulerServeRetentionFlag(t *testing.T) {
	root := t.TempDir()
	got, err := ParseArguments([]string{"scheduler", "serve", "--root", root, "--retention-older-than", "30d"})
	if err != nil || got.SchedulerRetentionOlderThan != "30d" || got.schedulerRetentionAge != 30*24*time.Hour {
		t.Fatalf("serve flag = %+v %v", got, err)
	}
	for name, argv := range map[string][]string{
		"zero age":       {"scheduler", "serve", "--root", root, "--retention-older-than", "0d"},
		"seconds":        {"scheduler", "serve", "--root", root, "--retention-older-than", "90s"},
		"status flag":    {"scheduler", "status", "--root", root, "--retention-older-than", "30d"},
		"legacy runtime": {"scheduler", "run", "--root", root, "--retention-older-than", "30d"},
	} {
		if _, err := ParseArguments(argv); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestSchedulerStatusHumanOutputShowsRetention(t *testing.T) {
	finished := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	due := finished.Add(host.RetentionInterval)
	var output strings.Builder
	writeHumanSchedulerResponse(&output, &SchedulerResponse{State: "ready", Retention: &host.RetentionStatus{
		State: host.RetentionIdle, OlderThan: "30d", NextDueAt: &due,
		LastRun: &host.RetentionRun{FinishedAt: finished, Outcome: host.RetentionSkipped, ReasonCode: pruneBlockedTransition, NextAction: pruneNextRerun, Counts: host.RetentionCounts{CleanupPending: 1}},
	}})
	want := "retention state=idle older_than=30d next_due_at=2026-12-13T10:00:00Z last_outcome=skipped last_finished_at=2026-12-12T10:00:00Z retired=0 reclaimed=0 refused=0 cleanup_pending=1 faulted=0 reason_code=runtime_transition_pending last_next_action=rerun_prune\n"
	if !strings.Contains(output.String(), want) {
		t.Fatalf("human status = %q", output.String())
	}
	output.Reset()
	writeHumanSchedulerResponse(&output, &SchedulerResponse{State: "ready", Retention: &host.RetentionStatus{State: host.RetentionUnknown, Reason: "retention_unobserved"}})
	if !strings.Contains(output.String(), "retention state=unknown reason=retention_unobserved\n") {
		t.Fatalf("unknown human status = %q", output.String())
	}
}
