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

	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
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

func retiredIDs(t *testing.T, f *pruneFixture) []string {
	t.Helper()
	var retired []string
	for _, id := range []string{strings.Repeat("1", 32), strings.Repeat("2", 32), strings.Repeat("3", 32), strings.Repeat("4", 32)} {
		record, err := f.Store.ReadTaskRetirementContext(t.Context(), id)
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
	config := schedulerretention.Config("1h", automaticRoot.environment(nil).Automatic(automaticRoot.Root, time.Hour, fixtureRegistry), &summary)
	if config.OlderThan != "1h" || config.Run == nil {
		t.Fatalf("retention config = %+v", config)
	}
	run := config.Run(t.Context())

	if want := slices.Sorted(slices.Values(eligible)); !slices.Equal(retiredIDs(t, manualRoot), want) || !slices.Equal(retiredIDs(t, automaticRoot), want) {
		t.Fatalf("retired manual=%v automatic=%v want %v", retiredIDs(t, manualRoot), retiredIDs(t, automaticRoot), want)
	}
	if run.Outcome != hostretention.Completed || hostretention.Counts(manual.Counts) != run.Counts || !maps.Equal(manual.Refusals, run.Refusals) {
		t.Fatalf("automatic run %+v differs from manual report %+v", run, manual)
	}
	if !strings.Contains(summary.String(), "task retention outcome=completed retired=2 ") {
		t.Fatalf("stderr summary = %q", summary.String())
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
	config := schedulerretention.Config("1h", f.environment(nil).Automatic(f.Root, time.Hour, fixtureRegistry), &strings.Builder{})
	if run := config.Run(t.Context()); run.Outcome != hostretention.Skipped || run.ReasonCode != "maintenance_busy" || run.NextAction != prunepolicy.NextRerun || run.Counts.Retired != 0 {
		t.Fatalf("busy run = %+v", run)
	}
	f.RequireRetired(t, closed, false)
	if err = lease.Unlock(); err != nil {
		t.Fatal(err)
	}
	if run := config.Run(t.Context()); run.Outcome != hostretention.Completed || run.Counts.Retired != 1 {
		t.Fatalf("run after release = %+v", run)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("stderr closed") }

func TestAutomaticRetentionFaultsWhenItsSummaryCannotBeWritten(t *testing.T) {
	f := newPruneFixture(t)
	run := schedulerretention.Config("1h", f.environment(nil).Automatic(f.Root, time.Hour, fixtureRegistry), failingWriter{}).Run(t.Context())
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
	run := schedulerretention.Config("1h", f.environment(nil).Automatic(f.Root, time.Hour, fixtureRegistry), &strings.Builder{}).Run(t.Context())
	if run.Outcome != hostretention.Skipped || run.ReasonCode != pruneBlockedNoBootstrap || run.Counts.Examined != 0 {
		t.Fatalf("lease-less automatic run = %+v", run)
	}
}
