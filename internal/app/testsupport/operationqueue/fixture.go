package operationqueue

import (
	"context"
	"os"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	launchfixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	lineagefixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/lineage"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"

	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/ownerrelease"
)

type Hooks struct{ Prepare func() }

// Runtime resolves the test binary as the managed runner and
// reopens the fixture supervisor binding for every scheduling transaction.
type Runtime struct {
	saved   workspacesubmission.OperationRuntime
	runner  string
	binding supervisorref.SupervisorRef
	hooks   *Hooks
}

func (r Runtime) ManagedRunner() (string, error) { return r.runner, nil }

func (r Runtime) PrepareManaged(ctx context.Context, store *taskdir.Store, runner string) (string, *pueue.Client, error) {
	if hook := r.hooks.Prepare; hook != nil {
		hook()
	}
	client, err := r.saved.OpenSaved(ctx, store, r.binding, infrabinding.SavedBindingSource{})
	return runner, client, err
}

func (r Runtime) OpenSaved(ctx context.Context, store *taskdir.Store, saved supervisorref.SupervisorRef, source infrabinding.SavedBindingSource) (*pueue.Client, error) {
	return r.saved.OpenSaved(ctx, store, saved, source)
}

type Fixture struct {
	Lineage  lineagefixture.Repository
	Inputs   workspacecase.Inputs
	Options  workspacesubmission.OperationOptions
	Runtime  Runtime
	Hooks    *Hooks
	Adds     *atomic.Int32
	Enqueues *atomic.Int32
}

func New(t *testing.T, bind workspacecase.Bind) Fixture {
	t.Helper()
	return In(t, bind, lineagefixture.New(t))
}

// OwnerRelease runs the calling test's fault half in a child
// process, because a failed owner release keeps its locked descriptor until
// exit. Supervisor and runtime handles cannot cross processes, so the child
// builds the fixture inside the parent-owned base. The parent returns false
// after proving every recorded operation owner free.
func OwnerRelease(t *testing.T, bind workspacecase.Bind) (Fixture, bool) {
	t.Helper()
	base := ownerrelease.NewOwnerReleaseBase(t)
	if !base.Child() {
		base.RunChild(t, lineagefixture.StateRoot(base.Dir))
		return Fixture{}, false
	}
	return In(t, bind, lineagefixture.NewIn(t, base.Dir, "sha1")), true
}

func In(t *testing.T, bind workspacecase.Bind, lineage lineagefixture.Repository) Fixture {
	t.Helper()
	supervisor, _ := terminalfixture.NewSupervisor(t, lineage.Store)
	adds, enqueues := &atomic.Int32{}, &atomic.Int32{}
	observer := func(event queueprotocol.CommandEvent) {
		if event.Stage != "entry" || slices.Contains(event.Argv, "--help") {
			return
		}
		if slices.Contains(event.Argv, "add") {
			adds.Add(1)
		}
		if slices.Contains(event.Argv, "enqueue") {
			enqueues.Add(1)
		}
	}
	inputs := workspacecase.Inputs{InitialSupervisorExecutable: supervisor.Binding().ClientExecutable, SupervisorOptions: pueue.Options{Environment: os.Environ(), Observer: observer}, Environment: os.Environ()}
	options := bind(inputs)
	hooks := &Hooks{}
	runtime := Runtime{saved: options.Runtime, runner: launchfixture.Executable(t), binding: supervisor.Binding(), hooks: hooks}
	options.Runtime = runtime
	return Fixture{Lineage: lineage, Inputs: inputs, Options: options, Runtime: runtime, Hooks: hooks, Adds: adds, Enqueues: enqueues}
}

func (f Fixture) Context() context.Context { return f.Lineage.Scope.Context }

func (f Fixture) RequireAdds(t *testing.T, want int32) {
	t.Helper()
	if got := f.Adds.Load(); got != want {
		t.Fatalf("supervisor adds = %d, want %d", got, want)
	}
}
