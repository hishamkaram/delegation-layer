package prunecommand

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/prunepolicy"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulerretention"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// retentionParityFixture builds the same history in a fresh root: two
// eligible never-started tasks, one with a queue row and one still open.
func retentionParityFixture(t *testing.T) (*pruneFixture, []string) {
	t.Helper()
	f := newPruneFixture(t)
	eligible := []string{f.Task(t, true), f.Task(t, true)}
	queued := f.Task(t, true)
	f.QueueRow(queued)
	f.Task(t, false)
	return f, eligible
}

func retiredIDs(ctx context.Context, t *testing.T, f *pruneFixture) []string {
	t.Helper()
	var retired []string
	for _, id := range []string{strings.Repeat("1", 32), strings.Repeat("2", 32), strings.Repeat("3", 32), strings.Repeat("4", 32)} {
		record, err := f.Store.ReadTaskRetirementContext(ctx, id)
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
	var summary strings.Builder
	config := schedulerretention.Config("1h", automaticRoot.environment(nil).Automatic(automaticRoot.Root, automaticRoot.Store.PinRootContext, time.Hour, fixtureRegistry), &summary)
	if config.OlderThan != "1h" || config.Run == nil {
		t.Fatalf("retention config = %+v", config)
	}
	starts := 0
	run := config.Run(t.Context(), func(ctx context.Context) error {
		starts++
		contender := automaticRoot.prune(t, ctx, true, automaticRoot.environment(nil))
		requireBlockedPrune(t, requirePruneReport(t, contender, 3), "retention_busy")
		if ids := retiredIDs(ctx, t, automaticRoot); len(ids) != 0 {
			t.Fatalf("retired before checkpoint: %v", ids)
		}
		return ctx.Err()
	})
	if starts != 1 {
		t.Fatalf("checkpoint count = %d", starts)
	}

	manualIDs, automaticIDs := retiredIDs(t.Context(), t, manualRoot), retiredIDs(t.Context(), t, automaticRoot)
	if want := slices.Sorted(slices.Values(eligible)); !slices.Equal(manualIDs, want) || !slices.Equal(automaticIDs, want) {
		t.Fatalf("retired manual=%v automatic=%v want %v", manualIDs, automaticIDs, want)
	}
	if run.Outcome != hostretention.Completed || hostretention.Counts(manual.Counts) != run.Counts || !maps.Equal(manual.Refusals, run.Refusals) {
		t.Fatalf("automatic run %+v differs from manual report %+v", run, manual)
	}
	if !strings.Contains(summary.String(), "task retention outcome=completed retired=2 ") {
		t.Fatalf("stderr summary = %q", summary.String())
	}
}

func TestAutomaticRetentionRequiresWinningProbeAndCheckpoint(t *testing.T) {
	f := newPruneFixture(t)
	id := f.Task(t, true)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(f.Root, alias); err != nil {
		t.Fatal(err)
	}
	execute := f.environment(nil).Automatic(alias, f.Store.PinRootContext, time.Hour, fixtureRegistry)
	removeProbeDirectory(t, f.Root)
	// A regular file blocks the actual probe. A preview must still work.
	path := filepath.Join(f.Root, ".probe")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	requirePruneReport(t, f.prune(t, t.Context(), false, f.environment(nil)), 0)
	fail := observedPrune(execute(t.Context(), unexpectedCheckpoint(t)))
	if got := requirePruneReport(t, fail, 1); fail.err == nil || got.Counts.Examined != 0 {
		t.Fatalf("probe refusal: %+v %v", got, fail.err)
	}
	f.RequireRetired(t, id, false)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	missing := observedPrune(execute(t.Context(), nil))
	if !errors.Is(missing.err, task.ErrInvalidPermit) || missing.code != 1 {
		t.Fatalf("missing checkpoint: code=%d err=%v", missing.code, missing.err)
	}
	f.RequireRetired(t, id, false)

	// A failed probe or checkpoint must release the lock. The same
	// directory through its canonical alias can win and retire the task.
	report := requirePruneReport(t, observedPrune(execute(t.Context(), allowApply)), 0)
	if report.Counts.Retired != 1 {
		t.Fatalf("retry after failed preflight: %+v", report)
	}
	f.RequireRetired(t, id, true)
}

func TestAutomaticRetentionInterruptedCheckpointPreservesIndependentFaults(t *testing.T) {
	f := newPruneFixture(t)
	id := f.Task(t, true)
	execute := f.environment(nil).Automatic(f.Root, f.Store.PinRootContext, time.Hour, fixtureRegistry)
	for _, tc := range []struct {
		name       string
		checkpoint func(ctx context.Context) error
		outcome    string
	}{
		{"before stage", allowApply, hostretention.Interrupted},
		{"after commit", func(context.Context) error { return nil }, hostretention.Interrupted},
		{"storage fault", func(ctx context.Context) error {
			return &controlfact.ControlFactError{
				ResourceKind: "scheduler", FactKind: "policy", Name: "retention",
				ReasonCode: "retention_start_unconfirmed", NextAction: "review_retirement_evidence",
				Cause: errors.Join(ctx.Err(), os.ErrPermission),
			}
		}, hostretention.Fault},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			result := observedPrune(execute(ctx, func(runCtx context.Context) error {
				cancel()
				return tc.checkpoint(runCtx)
			}))
			run := schedulerretention.Classify(result.response, result.code, result.err)
			if run.Outcome != tc.outcome || run.Counts.Examined != 0 {
				t.Fatalf("canceled checkpoint: %+v, %v", run, result.err)
			}
			if tc.outcome == hostretention.Fault && (!errors.Is(result.err, os.ErrPermission) ||
				!errors.Is(result.err, context.Canceled) || run.ReasonCode != "retention_start_unconfirmed" || run.NextAction != "review_retirement_evidence") {
				t.Fatalf("checkpoint failure lost: %+v, %v", run, result.err)
			}
			f.RequireRetired(t, id, false)
		})
	}
}

// The waiting lock selects on Done after a failed flock. Cancel at that
// boundary with the unrelated EX owner still holding the real kernel lock.
type cancelProbeWait struct {
	context.Context
	cancel context.CancelFunc
}

func (c cancelProbeWait) Done() <-chan struct{} {
	c.cancel()
	return c.Context.Done()
}

func TestRetentionCancellationWaitingForProbeIsInterrupted(t *testing.T) {
	for _, mode := range []string{"automatic", "manual"} {
		t.Run(mode, func(t *testing.T) { testCanceledProbe(t, mode == "automatic") })
	}
}

func testCanceledProbe(t *testing.T, automatic bool) {
	t.Helper()
	f := newPruneFixture(t)
	id := f.Task(t, true)
	removeProbeDirectory(t, f.Root)
	lease, err := filelease.OpenLockFile(filepath.Join(f.Root, ".maintenance.lock"), filelease.LockLevelMaintenance)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = lease.LockEX(t.Context()); err != nil {
		t.Fatal(err)
	}
	execute := f.environment(nil).Automatic(f.Root, f.Store.PinRootContext, time.Hour, fixtureRegistry)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	prune := func(runCtx context.Context, callback func(context.Context) error) pruneObservation {
		if automatic {
			return observedPrune(execute(runCtx, callback))
		}
		return f.prune(t, runCtx, true, f.environment(nil))
	}
	result := prune(cancelProbeWait{ctx, cancel}, unexpectedCheckpoint(t))
	if err = lease.Unlock(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(f.Root, ".retention.lock")); err != nil {
		t.Fatalf("never reached the winning probe: %v", err)
	}
	if _, err = os.Stat(filepath.Join(f.Root, ".probe")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("probe scratch created while canceled: %v", err)
	}
	f.RequireRetired(t, id, false)
	requireProbeInterrupted(t, ctx, result)
	// A later invocation can win and retire the previously untouched task.
	requirePruneReport(t, prune(t.Context(), allowApply), 0)
	f.RequireRetired(t, id, true)
}

func requireProbeInterrupted(t *testing.T, ctx context.Context, result pruneObservation) {
	t.Helper()
	run := schedulerretention.Classify(result.response, result.code, result.err)
	if !errors.Is(ctx.Err(), context.Canceled) || result.code != 3 || result.err != nil || run.Outcome != hostretention.Interrupted || run.Counts != (hostretention.Counts{}) {
		t.Fatalf("canceled probe: code=%d run=%+v err=%v", result.code, run, result.err)
	}
	if report := requirePruneReport(t, result, 3); !report.Interrupted || report.NextAction != "rerun_prune" || report.Complete || report.ReasonCode != "" {
		t.Fatalf("expected partial progress without a refusal: %+v", report)
	}
}

// TestAutomaticRetentionSkipsWhileAnotherOwnerHoldsMaintenance drives a real
// busy activation through the scheduler callback: another holder's shared
// maintenance lease makes the first retirement's activation busy.
func TestAutomaticRetentionSkipsWhileAnotherOwnerHoldsMaintenance(t *testing.T) {
	f := newPruneFixture(t)
	closed := f.Task(t, true)
	lease, err := filelease.OpenLockFile(filepath.Join(f.Root, ".maintenance.lock"), filelease.LockLevelMaintenance)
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
	config := schedulerretention.Config("1h", f.environment(nil).Automatic(f.Root, f.Store.PinRootContext, time.Hour, fixtureRegistry), &strings.Builder{})
	if run := config.Run(t.Context(), allowApply); run.Outcome != hostretention.Skipped || run.ReasonCode != "maintenance_busy" || run.NextAction != prunepolicy.NextRerun || run.Counts.Retired != 0 {
		t.Fatalf("busy run = %+v", run)
	}
	f.RequireRetired(t, closed, false)
	if err = lease.Unlock(); err != nil {
		t.Fatal(err)
	}
	if run := config.Run(t.Context(), allowApply); run.Outcome != hostretention.Completed || run.Counts.Retired != 1 {
		t.Fatalf("run after release = %+v", run)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("stderr closed") }

func TestAutomaticRetentionFaultsWhenItsSummaryCannotBeWritten(t *testing.T) {
	f := newPruneFixture(t)
	run := schedulerretention.Config("1h", f.environment(nil).Automatic(f.Root, f.Store.PinRootContext, time.Hour, fixtureRegistry), failingWriter{}).Run(t.Context(), allowApply)
	if run.Outcome != hostretention.Fault || run.ReasonCode != "retention_report_failed" || run.NextAction != prunepolicy.NextReport {
		t.Fatalf("unwritable summary = %+v", run)
	}
}

func TestAutomaticRetentionSkipsARootWithoutABootstrapLease(t *testing.T) {
	f := newPruneFixture(t)
	f.Task(t, true)
	if err := os.Remove(filepath.Join(f.Root, ".supervisor", "bootstrap.lock")); err != nil {
		t.Fatal(err)
	}
	run := schedulerretention.Config("1h", f.environment(nil).Automatic(f.Root, f.Store.PinRootContext, time.Hour, fixtureRegistry), &strings.Builder{}).Run(t.Context(), allowApply)
	if run.Outcome != hostretention.Skipped || run.ReasonCode != pruneBlockedNoBootstrap || run.Counts.Examined != 0 {
		t.Fatalf("lease-less automatic run = %+v", run)
	}
}
