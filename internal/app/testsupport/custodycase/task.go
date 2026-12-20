package custodycase

import (
	"context"
	"testing"

	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/guardianrun"
	wakefixture "github.com/hishamkaram/delegation-layer/internal/app/maintenancewake/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/queuecleanup"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"
	"github.com/hishamkaram/delegation-layer/internal/guardian"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// RequirePublicRequest requires a public observer to leave custody to
// the owner and persist one runnable full wake for it.
func RequirePublicRequest(t *testing.T, root string, registration *lifetimerecord.LifetimeRegistrationRecord, before wakefixture.Wake) {
	t.Helper()
	if !custodyfixture.Pending(t, registration) {
		t.Fatal("the public path released custody")
	}
	wakefixture.RequireFull(t, root, before)
}

// RunOwner runs the elected owner's full custody phase with no
// captured queue rows.
func RunOwner(t *testing.T, root string) {
	t.Helper()
	if err := queuecleanup.ReleaseCustody(t.Context(), root, supervisorref.SupervisorRef{}, pueue.PrivateTerminalCustodyScope{Full: true}); err != nil {
		t.Fatal(err)
	}
}

// Turn is one closed or open task lifetime with a bound view,
// completed by a guardian whose own run failed.
type Turn struct {
	store        *taskdir.Store
	Task         *taskdir.TaskDir
	taskID       string
	private      bool
	Registration *lifetimerecord.LifetimeRegistrationRecord
}

func New(t *testing.T, cause string, private bool) Turn {
	t.Helper()
	store, td, request := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	if private {
		wakefixture.MakeBase(t, store.Root)
	}
	registration := custodyfixture.RecordLifetime(t, td, custodyfixture.NewPlacement(t), cause)
	custodyfixture.BindView(t, registration)
	return Turn{store: store, Task: td, taskID: request.TaskID, private: private, Registration: registration}
}

func (r Turn) Root() string { return r.store.Root }

func NewPrivate(t *testing.T, store *taskdir.Store, taskID, cause string) Turn {
	t.Helper()
	td, registration := custodyfixture.NewPlaced(t, store, taskID, supervisorroot.ConfigPath(store.Root), cause)
	return Turn{store: store, Task: td, taskID: taskID, private: true, Registration: registration}
}

// Complete runs the guardian's post-run composition and requires its result
// to stay the guardian's own.
func (r Turn) Complete(t *testing.T, inspectionRun bool, closure guardianclosure.DurableClosureRecords, runtime guardianrun.Runtime) {
	t.Helper()
	var failed *guardian.Guardian
	wantErr := failed.Run(context.Background())

	parsed := runnerargs.Values{Root: r.store.Root, TaskID: r.taskID, Inspection: inspectionRun}
	if err := runtime.Complete(failed, closure, r.private, r.store, parsed); err == nil || err.Error() != wantErr.Error() {
		t.Fatalf("guardian result = %v, want unchanged %v", err, wantErr)
	}
}
