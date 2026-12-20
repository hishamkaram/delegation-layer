package hostfixture

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Guard func(context.Context, string, func() error) error

func (g Guard) GuardDaemonStart(ctx context.Context, root string, start func() error) error {
	return g(ctx, root, start)
}

func (g Guard) GuardPrivateGenerationCommit(ctx context.Context, root string, commit func() error) error {
	return g(ctx, root, commit)
}

type Wait func(string, int, <-chan struct{}) error

func (w Wait) RegisterDaemonWait(root string, pid int, done <-chan struct{}) error {
	return w(root, pid, done)
}

type Input struct {
	Origin    infraorigin.Origin
	Artifacts infrastartup.Artifacts
	Defaulted infralaunch.LaunchContext
	Selected  infralaunch.LaunchContext
}

func New(t *testing.T) Input {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := taskdir.InitStore(filepath.Join(base, "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	origin, err := infraorigin.NewOrigin(store.Root, store.RootID)
	if err != nil {
		t.Fatal(err)
	}
	defaulted := infralaunch.LaunchContext{
		Protocol: infraprotocol.RecordProtocolVersion, Root: store.Root, RootID: store.RootID, OS: runtime.GOOS,
		ControlEnvironment: []string{"CONTROL=epoch-default"}, MaintenanceEnvironment: []string{"MAINTENANCE=epoch-default"}, SupervisorExecutable: filepath.Join(store.Root, "pueue"),
	}
	selected := defaulted.Clone()
	selected.SupervisorExecutable = filepath.Join(store.Root, "request-selected", "pueue")
	selected.ControlEnvironment = []string{"CONTROL=request-selected"}
	selected.MaintenanceEnvironment = []string{"MAINTENANCE=request-selected"}
	// These paths test composition only. No executable/native authority is
	// claimed, and no fixture process is started.
	return Input{
		Origin: origin, Defaulted: defaulted, Selected: selected,
		Artifacts: infrastartup.Artifacts{Runner: filepath.Join(store.Root, "runner")},
	}
}

func Inert() (infrastructure.ResidentGuards, infrastructure.DaemonWaitOwner) {
	return Guard(func(context.Context, string, func() error) error { return nil }),
		Wait(func(string, int, <-chan struct{}) error { return nil })
}
