package prunecommand

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	prunetest "github.com/hishamkaram/delegation-layer/internal/app/prunecommand/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/prunefacts"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

const interruptedExit = 42

type childRequest struct {
	Root, RootID string
	Clock        time.Time
	InterruptAt  string
}

// Re-exec the same test executable in place with no inherited Delegate
// configuration. The parent owns the disposable root and waits for every exit.
func runPruneChild(t *testing.T, f *pruneFixture, root, interruptAt string) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	request, err := json.Marshal(childRequest{Root: root, RootID: f.Store.RootID, Clock: f.Clock, InterruptAt: interruptAt})
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(executable, "-test.run=^TestPruningInSeparateProcesses$", "-test.count=1", hanglimit.ChildTimeout, "-test.v")
	child.Dir = t.TempDir()
	child.Env = []string{"DELEGATE_TEST_PRUNE_CHILD=1"}
	child.Stdin = bytes.NewReader(request)
	output, runErr := child.CombinedOutput()
	if child.ProcessState == nil || !child.ProcessState.Exited() {
		t.Fatalf("prune child did not exit normally: %v: %s", runErr, output)
	}
	if interruptAt != "" {
		var exit *exec.ExitError
		if !errors.As(runErr, &exit) || exit.ExitCode() != interruptedExit {
			t.Fatalf("child missed %s: %v: %s", interruptAt, runErr, output)
		}
	} else if runErr != nil || !bytes.Contains(output, []byte("--- PASS: TestPruningInSeparateProcesses")) {
		t.Fatalf("child did not prove contention: %v: %s", runErr, output)
	}
}

func TestPruningInSeparateProcesses(t *testing.T) {
	if os.Getenv("DELEGATE_TEST_PRUNE_CHILD") == "1" {
		executePruneChild(t)
		return
	}
	exerciseRetentionExclusion(t, func(t *testing.T, f *pruneFixture, alias string) {
		runPruneChild(t, f, alias, "")
	})
}

func executePruneChild(t *testing.T) {
	t.Helper()
	var input childRequest
	if err := json.NewDecoder(os.Stdin).Decode(&input); err != nil {
		t.Fatal(err)
	}
	store, err := taskdir.OpenExistingStoreMetadataContext(t.Context(), input.Root, fixtureRegistry())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if store.RootID != input.RootID {
		t.Fatal("fixture identity changed")
	}
	f := &pruneFixture{State: &prunetest.State{Root: input.Root, Store: store, Clock: input.Clock}}
	if input.InterruptAt == "" {
		requireCompetingPrunesBlocked(t, f, input.Root)
		return
	}
	env := f.environment(nil)
	observe := env.observeQueue
	env.observeQueue = func(ctx context.Context, active *taskdir.Store) (prunefacts.Queue, error) {
		active.SetFaultInjector(&exitAtRetirement{phase: input.InterruptAt})
		return observe(ctx, active)
	}
	result := observedPrune(env.Automatic(input.Root, store.PinRootContext, time.Hour, fixtureRegistry)(t.Context(), allowApply))
	t.Fatalf("prune returned instead of stopping at %s: code=%d err=%v", input.InterruptAt, result.code, result.err)
}

// os.Exit deliberately bypasses all deferred cleanup in the child. The parent
// must be able to resume with a new descriptor on the existing lock inode.
type exitAtRetirement struct {
	faultfixture.BaseFaultInjector
	phase string
}

func (f *exitAtRetirement) stop(phase string) error {
	if f.phase == phase {
		os.Exit(interruptedExit)
	}
	return nil
}

func (f *exitAtRetirement) OnLink(_, dest string) error {
	if filepath.Base(filepath.Dir(dest)) == "ids" {
		return f.stop("before_record")
	}
	return nil
}

func (f *exitAtRetirement) OnAfterLinkDirBarrier(dest string) error {
	if filepath.Base(filepath.Dir(dest)) == "ids" {
		return f.stop("after_record")
	}
	return nil
}

func (f *exitAtRetirement) OnRetirementRename(string, string) error {
	return f.stop("before_move")
}

func (f *exitAtRetirement) OnRetirementBarrier(dir string) error {
	if filepath.Base(dir) == "tasks" {
		return f.stop("after_move")
	}
	return nil
}

func (f *exitAtRetirement) OnRetirementReclaim(string) error {
	return f.stop("reclaim")
}

func TestPruningResumesAfterOwnerExit(t *testing.T) {
	for _, phase := range []string{"before_record", "after_record", "before_move", "after_move", "reclaim"} {
		t.Run(phase, func(t *testing.T) {
			checkPruneRecovery(t, phase)
		})
	}
}

func checkPruneRecovery(t *testing.T, phase string) {
	t.Helper()
	f := newPruneFixture(t)
	id := f.Task(t, true)
	requireRetentionFeature(t, f, false)
	runPruneChild(t, f, f.Root, phase)
	requireRetentionFeature(t, f, true)
	before, err := f.Store.ReadTaskRetirementContext(t.Context(), id)
	if err != nil || (before == nil) != (phase == "before_record") {
		t.Fatalf("record after %s: %+v, %v", phase, before, err)
	}
	requireInterruptedLocation(t, f, id, phase == "after_move" || phase == "reclaim")
	retry := requirePruneReport(t, f.prune(t, t.Context(), true, f.environment(nil)), 0)
	if !retry.Complete || retry.Counts.Reclaimed != 1 || retry.Counts.CleanupPending != 0 {
		t.Fatalf("resume after %s: %+v", phase, retry)
	}
	f.RequireRetired(t, id, true)
	after, err := f.Store.ReadTaskRetirementContext(t.Context(), id)
	if err != nil || after == nil || before != nil && *after != *before {
		t.Fatalf("resume changed the record: before=%+v after=%+v err=%v", before, after, err)
	}
	if _, err := os.Lstat(filepath.Join(f.Root, ".retention", "trash", id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retired directory still present: %v", err)
	}
	if err := f.Store.ClassifyTaskAbsence(t.Context(), id, os.ErrNotExist); !errors.Is(err, taskretirement.ErrTaskPruned) {
		t.Fatalf("ID no longer fenced after resume: %v", err)
	}
}

func requireRetentionFeature(t *testing.T, f *pruneFixture, want bool) {
	t.Helper()
	var root rootrecord.RootRecord
	if err := controlrecord.DecodeStrict(testfile.Read(t, filepath.Join(f.Root, "root.json")), &root); err != nil {
		t.Fatal(err)
	}
	if err := rootrecord.ValidateRootRecord(&root); err != nil {
		t.Fatal(err)
	}
	if root.RootID != f.Store.RootID || slices.Contains(root.RequiredFeatures, rootfeature.TaskRetentionFeature) != want {
		t.Fatalf("root %q features %v, want root %q with retention active=%t", root.RootID, root.RequiredFeatures, f.Store.RootID, want)
	}
}

func requireInterruptedLocation(t *testing.T, f *pruneFixture, id string, moved bool) {
	t.Helper()
	_, sourceErr := os.Lstat(filepath.Join(f.Root, "tasks", id))
	_, trashErr := os.Lstat(filepath.Join(f.Root, ".retention", "trash", id))
	if moved {
		if !errors.Is(sourceErr, os.ErrNotExist) || trashErr != nil {
			t.Fatalf("expected only trash: source=%v trash=%v", sourceErr, trashErr)
		}
	} else if sourceErr != nil || !errors.Is(trashErr, os.ErrNotExist) {
		t.Fatalf("expected only source: source=%v trash=%v", sourceErr, trashErr)
	}
}
