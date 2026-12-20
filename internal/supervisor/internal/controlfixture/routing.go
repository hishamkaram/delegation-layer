package controlfixture

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type SelectedControlRouting struct {
	ControlRoutingFunc
	Saved        func(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error)
	Continuation func(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error)
	Manual       func(context.Context, *taskdir.Store, infralaunch.LaunchContext) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error)
}

type SavedRoutingFixtureConfig struct {
	Shared SavedRoutingFixtureShared `json:"shared"`
	Daemon SavedRoutingFixtureDaemon `json:"daemon"`
}

type SavedRoutingFixtureShared struct {
	SnapshotSharedConfig
	Permissions uint32 `json:"unix_socket_permissions"`
}

type SavedRoutingFixtureDaemon struct {
	ShellCommand []string `json:"shell_command"`
}

func NewSavedControlFixture(t *testing.T) ParentMigrationFixture {
	t.Helper()
	store, err := taskdir.InitStore(SnapshotFixtureRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	base := filepath.Dir(supervisorroot.ConfigPath(store.Root))
	if err = os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	config, err := controlrecord.MarshalCanonical(SavedRoutingFixtureConfig{Shared: SavedRoutingFixtureShared{SnapshotSharedConfig: SnapshotSharedConfig{
		PueueDirectory: filepath.Join(base, "data"), RuntimeDirectory: filepath.Join(base, "run"), UnixSocketPath: filepath.Join(base, "socket"),
		AliasFile: filepath.Join(base, "aliases.yml"), PIDPath: filepath.Join(base, "run", "pueue.pid"), SharedSecretPath: filepath.Join(base, "data", "shared_secret"),
		DaemonCert: filepath.Join(base, "data", "certs", "daemon.cert"), DaemonKey: filepath.Join(base, "data", "certs", "daemon.key"),
	}, Permissions: 0o700}, Daemon: SavedRoutingFixtureDaemon{ShellCommand: []string{"/bin/sh", "-c", "{{ pueue_command_string }}"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(supervisorroot.ConfigPath(store.Root), config, 0o600); err != nil {
		t.Fatal(err)
	}
	fixture := ParentMigrationFixture{Store: store, Status: filepath.Join(store.Root, "status.json")}
	if err = os.WriteFile(fixture.Status, []byte(`{"tasks":{},"groups":{"default":{"status":"Running","parallel_tasks":0}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fixture.Options = pueue.Options{Environment: []string{"HOME=" + store.Root, "CONTROL_FIXTURE_STATUS=" + fixture.Status}, PrivateMaintenanceEnvironment: []string{}, DaemonStartGuard: ControlFixtureNoStart{}, DaemonWaitOwner: ControlFixtureNoWait{}, WaitForPendingClose: true}
	fixture.Target = ParentMigrationPair(t, fixture, "routing")
	return fixture
}

func (r SelectedControlRouting) RecoverSaved(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext, source infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
	if r.Saved == nil {
		return infradisposition.Disposition{}, errors.New("unexpected saved routing")
	}
	return r.Saved(ctx, store, selected, source)
}

func (r SelectedControlRouting) PrepareContinuation(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext, source infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
	if r.Continuation == nil {
		return infradisposition.Disposition{}, errors.New("unexpected continuation routing")
	}
	return r.Continuation(ctx, store, selected, source)
}

func (r SelectedControlRouting) MigrateOwn(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error) {
	if r.Manual == nil {
		return infradisposition.Disposition{}, infrapreparation.ManualMigrationReport{}, errors.New("unexpected manual routing")
	}
	return r.Manual(ctx, store, selected)
}
