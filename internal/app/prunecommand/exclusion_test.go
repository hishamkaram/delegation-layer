package prunecommand

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	taskprune "github.com/hishamkaram/delegation-layer/internal/app/prune"
	"github.com/hishamkaram/delegation-layer/internal/app/prunefacts"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulerretention"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/lockfault"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rootstatus"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestAutomaticRetentionRejectsAnotherRootBeforeMutation(t *testing.T) {
	original, replacement := newPruneFixture(t), newPruneFixture(t)
	closed := replacement.Task(t, true)
	removeProbeDirectory(t, replacement.Root)
	before := rootstatus.Snapshot(t, replacement.Root)
	for _, pin := range []func(context.Context) (taskdir.RootPin, error){original.Store.PinRootContext, nil} {
		automatic := replacement.environment(nil).Automatic(replacement.Root, pin, time.Hour, fixtureRegistry)
		result := observedPrune(automatic(t.Context(), unexpectedCheckpoint(t)))
		report := requirePruneReport(t, result, 1)
		run := schedulerretention.Classify(result.response, result.code, result.err)
		if !errors.Is(result.err, taskfault.ErrIdentityMismatch) || report.Counts != (taskprune.Counts{}) ||
			run.Outcome != hostretention.Fault || run.ReasonCode != "retention_root_mismatch" || run.NextAction != "stop_and_report" {
			t.Fatalf("changed root: report=%+v err=%v run=%+v", report, result.err, run)
		}
		replacement.RequireRetired(t, closed, false)
		rootstatus.RequireUnchanged(t, replacement.Root, before)
	}
}

// The ordinary snapshot deliberately ignores probe directory timestamps.
// An absent scratch parent makes even a completed probe observable.
func removeProbeDirectory(t *testing.T, root string) {
	t.Helper()
	if err := os.Remove(filepath.Join(root, ".probe")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestAutomaticRetentionRejectsReplacedDirectoryWithOriginalID(t *testing.T) {
	f := newPruneFixture(t)
	automatic := f.environment(nil).Automatic(f.Root, f.Store.PinRootContext, time.Hour, fixtureRegistry)
	old := filepath.Join(filepath.Dir(f.Root), "old")
	if err := os.Rename(f.Root, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"root.json", ".maintenance.lock"} {
		data, err := os.ReadFile(filepath.Join(old, name))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(f.Root, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := rootstatus.Snapshot(t, f.Root)
	result := observedPrune(automatic(t.Context(), unexpectedCheckpoint(t)))
	run := schedulerretention.Classify(result.response, result.code, result.err)
	if !errors.Is(result.err, taskfault.ErrIdentityMismatch) || run.Outcome != hostretention.Fault || run.ReasonCode != "retention_root_mismatch" {
		t.Errorf("replaced root: err=%v run=%+v", result.err, run)
	}
	rootstatus.RequireUnchanged(t, f.Root, before)
}

func TestAutomaticRetentionRequiresLiveHostPin(t *testing.T) {
	f := newPruneFixture(t)
	host, err := taskdir.OpenExistingStoreMetadataContext(t.Context(), f.Root, fixtureRegistry())
	if err != nil {
		t.Fatal(err)
	}
	automatic := f.environment(nil).Automatic(f.Root, host.PinRootContext, time.Hour, fixtureRegistry)
	if err := host.Close(); err != nil {
		t.Fatal(err)
	}
	removeProbeDirectory(t, f.Root)
	before := rootstatus.Snapshot(t, f.Root)
	result := observedPrune(automatic(t.Context(), unexpectedCheckpoint(t)))
	run := schedulerretention.Classify(result.response, result.code, result.err)
	if !errors.Is(result.err, os.ErrClosed) || run.Outcome != hostretention.Fault ||
		run.ReasonCode != "retention_root_unavailable" || run.NextAction != "stop_and_report" {
		t.Fatalf("lost host pin: err=%v run=%+v", result.err, run)
	}
	rootstatus.RequireUnchanged(t, f.Root, before)
}

func TestRetentionBusyPrecedesMaintenanceAndProbe(t *testing.T) {
	f := newPruneFixture(t)
	release, err := f.Store.TryAcquireRetentionContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := release(); err != nil {
			t.Error(err)
		}
	})
	removeProbeDirectory(t, f.Root)
	before := rootstatus.Snapshot(t, f.Root)
	t.Run("before activation", func(t *testing.T) {
		requireCompetingPrunesBlocked(t, f, f.Root)
		rootstatus.RequireUnchanged(t, f.Root, before)
	})
	t.Run("during activation", func(t *testing.T) {
		maintenance, err := filelease.OpenLockFile(filepath.Join(f.Root, ".maintenance.lock"), filelease.LockLevelMaintenance)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := maintenance.Close(); err != nil {
				t.Error(err)
			}
		})
		if err := maintenance.LockEX(t.Context()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := maintenance.Unlock(); err != nil {
				t.Error(err)
			}
		})
		requireCompetingPrunesBlocked(t, f, f.Root)
		rootstatus.RequireUnchanged(t, f.Root, before)
	})
}

func requireCompetingPrunesBlocked(t *testing.T, f *pruneFixture, alias string) {
	t.Helper()
	// Bound a regression that waits on the owner instead of returning busy.
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	manual := observedPrune(f.environment(nil).Run(ctx, alias, time.Hour, true, fixtureRegistry))
	report := requirePruneReport(t, manual, 3)
	requireBlockedPrune(t, report, "retention_busy")
	if manual.err != nil || report.Counts != (taskprune.Counts{}) || report.ScheduleObservation != prunefacts.Unavailable ||
		report.QueueObservation != prunefacts.Unavailable {
		t.Fatalf("manual contender entered the transaction: %+v, %v", report, manual.err)
	}
	var summary strings.Builder
	auto := f.environment(nil).Automatic(alias, f.Store.PinRootContext, time.Hour, fixtureRegistry)
	run := schedulerretention.Config("1h", auto, &summary).Run(ctx, unexpectedCheckpoint(t))
	if run.Outcome != hostretention.Skipped || run.ReasonCode != "retention_busy" || run.NextAction != "rerun_prune" ||
		run.Counts != (hostretention.Counts{}) || !strings.Contains(summary.String(), "reason_code=retention_busy next_action=rerun_prune") {
		t.Fatalf("automatic contender: %+v, %s", run, &summary)
	}
}

// Stop before bootstrap EX, including between two released batches. Holding
// bootstrap here could accidentally serialize the contenders on the wrong lock.
func exerciseRetentionExclusion(t *testing.T, compete func(*testing.T, *pruneFixture, string)) {
	t.Helper()
	for _, owner := range []string{"manual", "automatic"} {
		t.Run(owner, func(t *testing.T) {
			exerciseRetentionOwner(t, owner, compete)
		})
	}
}

func exerciseRetentionOwner(t *testing.T, owner string, compete func(*testing.T, *pruneFixture, string)) {
	t.Helper()
	f := newPruneFixture(t)
	first, second := f.Task(t, true), f.Task(t, true)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(f.Root, alias); err != nil {
		t.Fatal(err)
	}
	env := f.environment(nil)
	env.batchTasks = 1
	bootstrap := env.bootstrap
	batch := 0
	env.bootstrap = func(ctx context.Context, root string, fn func(context.Context) error) error {
		batch++
		if batch == 1 || batch == 2 || batch == 4 {
			f.RequireRetired(t, first, batch > 1)
			f.RequireRetired(t, second, batch > 2)
			if batch == 4 {
				requireInTrash(t, f, second)
			}
			before := rootstatus.Snapshot(t, f.Root)
			compete(t, f, alias)
			rootstatus.RequireUnchanged(t, f.Root, before)
		}
		return bootstrap(ctx, root, fn)
	}
	var result pruneObservation
	if owner == "automatic" {
		result = observedPrune(env.Automatic(f.Root, f.Store.PinRootContext, time.Hour, fixtureRegistry)(t.Context(), allowApply))
	} else {
		result = f.prune(t, t.Context(), true, env)
	}
	report := requirePruneReport(t, result, 0)
	if batch < 4 || !report.Complete || report.Counts.Retired != 2 || report.Counts.Reclaimed != 2 {
		t.Fatalf("owner completed %d batches: %+v", batch, report)
	}
	f.RequireRetired(t, first, true)
	f.RequireRetired(t, second, true)
	retry := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if !retry.Complete || retry.Counts != (taskprune.Counts{}) {
		t.Fatalf("retry after release: %+v", retry)
	}
}

func TestRetentionExcludesContendersAcrossBatches(t *testing.T) {
	exerciseRetentionExclusion(t, requireCompetingPrunesBlocked)
}

func TestRetentionLeaseIsStableAndIndependentPerRoot(t *testing.T) {
	f, other := newPruneFixture(t), newPruneFixture(t)
	id := other.Task(t, true)
	path := filepath.Join(f.Root, ".retention.lock")
	func() {
		release, err := f.Store.TryAcquireRetentionContext(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := release(); err != nil {
				t.Error(err)
			}
		}()
		requirePruneReport(t, other.prune(t, t.Context(), true, other.environment(nil)), 0)
		other.RequireRetired(t, id, true)
	}()
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
		t.Fatalf("retention lock replaced or removed: %v", err)
	}
}

func TestRetentionReleaseFailureOutranksMaintenanceContention(t *testing.T) {
	f := newPruneFixture(t)
	id := f.Task(t, true)
	maintenance, err := filelease.OpenLockFile(filepath.Join(f.Root, ".maintenance.lock"), filelease.LockLevelMaintenance)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := maintenance.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := maintenance.LockSH(t.Context()); err != nil {
		t.Fatal(err)
	}
	fault := &lockfault.Unlock{Path: filepath.Join(f.Root, ".retention.lock"), Failure: fs.ErrPermission}
	env := f.environment(nil)
	observe := env.observeQueue
	env.observeQueue = func(ctx context.Context, store *taskdir.Store) (prunefacts.Queue, error) {
		store.SetFaultInjector(fault)
		return observe(ctx, store)
	}
	result := f.prune(t, t.Context(), true, env)
	report := requirePruneReport(t, result, 1)
	run := schedulerretention.Classify(result.response, result.code, result.err)
	if !fault.Fired || !errors.Is(result.err, fs.ErrPermission) || !errors.Is(result.err, task.ErrLockBusy) ||
		report.Complete || report.NextAction != "stop_and_report" || run.Outcome != hostretention.Fault ||
		run.ReasonCode != "retention_cleanup_failed" || run.NextAction != "stop_and_report" {
		t.Fatalf("joined release failure: %+v, %+v, %v", report, run, result.err)
	}
	f.RequireRetired(t, id, false)
	if err := maintenance.Unlock(); err != nil {
		t.Fatal(err)
	}
	// The final descriptor must have been closed even on failed unlock.
	requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	f.RequireRetired(t, id, true)
}
