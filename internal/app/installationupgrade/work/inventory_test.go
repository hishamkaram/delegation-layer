package work

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/upgraderesult"
	"github.com/hishamkaram/delegation-layer/internal/app/migrationqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/cancelqueue"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestInspectMissingAndUninitialized(t *testing.T) {
	runtime := Runtime{Registry: predicate.Default()}
	root := filepath.Join(t.TempDir(), "new-root")
	inv, err := runtime.Inspect(t.Context(), root)
	if err != nil || len(inv.IDs()) != 0 {
		t.Fatalf("fresh root: %+v %v", inv, err)
	}
	if _, err = os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("root initialized: %v", err)
	}
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	inv, err = runtime.Inspect(t.Context(), root)
	if err != nil || len(inv.IDs()) != 0 {
		t.Fatalf("empty root: %+v %v", inv, err)
	}
	if _, err = os.Lstat(filepath.Join(root, ".supervisor")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("supervisor initialized: %v", err)
	}
}

func TestObserveRefusesUnownedOrAmbiguousRows(t *testing.T) {
	root := strings.Repeat("a", 32)
	label := protocol.Identity{RootID: root, TaskID: strings.Repeat("b", 32)}.Label()
	foreign := protocol.Identity{RootID: strings.Repeat("c", 32), TaskID: strings.Repeat("d", 32)}.Label()
	active := status.Job{ID: 7, Label: &label, State: protocol.StateRunning}
	for _, tc := range []struct {
		name string
		jobs []status.Job
		want error
	}{
		{"foreign", []status.Job{{ID: 7, Label: &foreign, State: protocol.StateQueued}}, ErrUnsupportedWork},
		{"unlabeled", []status.Job{{ID: 7, State: protocol.StateStashed}}, ErrUnsupportedWork},
		{"unknown", []status.Job{{ID: 7, Label: &label, State: protocol.StateUnknown}}, protocol.ErrUnknown},
		{"duplicate label", []status.Job{active, {ID: 8, Label: &label, State: protocol.StateEnded}}, task.ErrEvidenceFault},
		{"reused address", []status.Job{active, {ID: 7, Label: &foreign, State: protocol.StateEnded}}, task.ErrEvidenceFault},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if rows, err := activeRows(root, tc.jobs); !errors.Is(err, tc.want) || len(rows) != 0 {
				t.Fatalf("exposed ambiguous candidates: %v %v", rows, err)
			}
		})
	}
}

type fixtureGuard struct{ root string }

func (f fixtureGuard) GuardPrivateGenerationCommit(ctx context.Context, root string, commit func() error) error {
	if root != f.root {
		return protocol.ErrBinding
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return commit()
}

func prepare(t *testing.T, fixture cancelqueue.Fixture) Runtime {
	t.Helper()
	runtime := Runtime{Options: fixture.Options(), Lookup: installation.ExecutableLookup{InitialExecutable: fixture.InitialExecutable()}, Registry: predicate.Default()}
	runtime.Options.PrivateGenerationGuard = fixtureGuard{root: fixture.Root()}
	runtime.Options.CoordinatedUpgrade = "upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	store, err := taskdir.OpenExistingStoreMetadataContext(t.Context(), fixture.Root(), runtime.Registry)
	if err != nil {
		t.Fatal(err)
	}
	pin, pinErr := store.PinRootContext(t.Context())
	if err = errors.Join(pinErr, store.Close()); err != nil {
		t.Fatal(err)
	}
	err = pueue.WithExistingBootstrapLockContext(t.Context(), fixture.Root(), func(ctx context.Context) error {
		_, beginErr := pueue.BeginCoordinatedUpgradeWithLock(ctx, pin, runtime.Options.CoordinatedUpgrade, runtime.Options)
		return beginErr
	})
	if err != nil {
		t.Fatal(err)
	}
	return runtime
}

func TestQueuedCancellationUnderCoordinatedFence(t *testing.T) {
	fixture := cancelqueue.NewForUpgrade(t)
	id := fixture.CreateTask(t)
	fixture.PublishReady(t)
	runtime := prepare(t, fixture)
	assertLiveDrain(t, fixture, runtime, infraupgrade.UpgradePending)
	inv, err := runtime.Inspect(t.Context(), fixture.Root())
	if err != nil || !slices.Equal(inv.IDs(), []string{id}) || !inv.Same(Inventory{Queued: []string{id}}) || inv.Same(Inventory{Running: []string{id}}) {
		t.Fatalf("inventory: %+v %v", inv, err)
	}
	stale := runtime
	stale.Options.CoordinatedUpgrade = "upgrade-v1:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if err = stale.Cancel(t.Context(), fixture.Root(), id); !errors.Is(err, upgradestate.ErrPrivateUpgradeOperation) {
		t.Fatalf("unverified cancellation: %v", err)
	}
	if err = runtime.Cancel(t.Context(), fixture.Root(), id); err != nil {
		t.Fatal(err)
	}
	if err = runtime.Cancel(t.Context(), fixture.Root(), id); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(fixture.CommandLog())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(log), "remove\n") != 1 || strings.Contains(string(log), "kill\n") {
		t.Fatalf("expected one queued cancellation, got %s", log)
	}
	fixture.ClearRows(t)
	assertLiveDrain(t, fixture, runtime, infraupgrade.UpgradeOK)
}

func assertLiveDrain(t *testing.T, fixture cancelqueue.Fixture, runtime Runtime, want infraupgrade.UpgradeCondition) {
	t.Helper()
	store, err := taskdir.OpenExistingStoreMetadataContext(t.Context(), fixture.Root(), runtime.Registry)
	if err != nil {
		t.Fatal(err)
	}
	pin, pinErr := store.PinRootContext(t.Context())
	if err = errors.Join(pinErr, store.Close()); err != nil {
		t.Fatal(err)
	}
	runtime.Options.PrivateMigrationAuthorizer = migrationqueue.Authorize
	var observed upgradestate.PrivateUpgradeObservation
	err = pueue.WithExistingBootstrapLockContext(t.Context(), fixture.Root(), func(ctx context.Context) error {
		var checkErr error
		observed, checkErr = pueue.CheckPrivateUpgradeDrainWithLock(ctx, pin, runtime.Options.CoordinatedUpgrade, runtime.Options)
		return checkErr
	})
	outcome, projectErr := upgraderesult.Project(observed, err)
	if projectErr != nil || outcome.Condition != want || outcome.ReasonCode != "" || outcome.Report.Phase != infraupgrade.UpgradeDraining {
		t.Fatalf("control projection: condition=%v reason=%q phase=%v err=%v cause=%v", outcome.Condition, outcome.ReasonCode, outcome.Report.Phase, projectErr, err)
	}
	if retained, aliasErr := recoveryalias.Matches(fixture.Root(), observed.Predecessor); aliasErr != nil || !retained {
		t.Fatalf("missing exact recovery alias: %v", aliasErr)
	}
}
