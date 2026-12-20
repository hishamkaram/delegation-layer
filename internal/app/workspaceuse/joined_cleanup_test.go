package workspaceuse

import (
	"context"
	"errors"
	"fmt"
	"testing"

	cleanupfixture "github.com/hishamkaram/delegation-layer/internal/app/workspaceuse/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspaceadmission "github.com/hishamkaram/delegation-layer/internal/workspaces/admission"
	workspacedispatch "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/dispatch"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

var errCheckpointAdmissionProbe = errors.New("checkpoint admission probe completed")

type checkpointAdmissionProbe struct {
	store *taskdir.Store
}

func (*checkpointAdmissionProbe) ManagedRunner() (string, error) {
	return "", errCheckpointAdmissionProbe
}

func (*checkpointAdmissionProbe) PrepareManaged(context.Context, *taskdir.Store, string) (string, *pueue.Client, error) {
	return "", nil, errCheckpointAdmissionProbe
}

func (*checkpointAdmissionProbe) OpenSaved(context.Context, *taskdir.Store, supervisorref.SupervisorRef, infrabinding.SavedBindingSource) (*pueue.Client, error) {
	return nil, errCheckpointAdmissionProbe
}

var _ workspacesubmission.OperationRuntime = (*checkpointAdmissionProbe)(nil)

// This fixture owns the native children, controls and coordinator resources.
// Cleanup releases children before parents on success and assertion failure.
type joinedWorkspaceChildren struct {
	resources *Resources
	controls  []*taskdir.ControlDir
	leases    []*taskdir.LifetimeOwnerLease
	causes    []error
	fault     *cleanupfixture.JoinedCleanupFault
}

func newJoinedWorkspaceChildren(t *testing.T) *joinedWorkspaceChildren {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	fixture := &joinedWorkspaceChildren{
		resources: &Resources{store: store},
		fault:     &cleanupfixture.JoinedCleanupFault{Name: ".lifetime-owner.lock", Cause: errors.New("joined lifetime unlock failure")},
	}
	t.Cleanup(func() { fixture.close(t) })
	for _, id := range []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"} {
		fixture.acquireChild(t, id)
	}
	return fixture
}

func (f *joinedWorkspaceChildren) acquireChild(t *testing.T, id string) {
	t.Helper()
	store := f.resources.store
	store.SetFaultInjector(nil)
	control, openErr := store.OpenInspectionContext(t.Context(), id, true)
	if control != nil {
		f.controls = append(f.controls, control)
	}
	if openErr != nil {
		t.Fatal(openErr)
	}
	lease, acquireErr := control.AcquireLifetimeOwner(t.Context())
	if lease != nil {
		f.leases = append(f.leases, lease)
	}
	if acquireErr != nil {
		t.Fatal(acquireErr)
	}
	store.SetFaultInjector(f.fault)
	f.causes = append(f.causes, lease.ReleaseWithError(errors.New(id)))
}

func (f *joinedWorkspaceChildren) close(t *testing.T) {
	t.Helper()
	f.resources.store.SetFaultInjector(nil)
	for _, lease := range f.leases {
		if closeErr := lease.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	}
	if closeErr := f.resources.close(); closeErr != nil {
		t.Error(closeErr)
	}
	for _, control := range f.controls {
		if closeErr := control.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}
}

func TestJoinedWorkspaceCleanupSettlesAllRetainedChildren(t *testing.T) {
	fixture := newJoinedWorkspaceChildren(t)
	resources, fault := fixture.resources, fixture.fault
	store := resources.store
	leases, causes := fixture.leases, fixture.causes
	joined := errors.Join(causes[0], fmt.Errorf("later: %w", causes[1]), causes[0])
	retainedErr := resources.CloseAfter(joined)
	var retained *CleanupError
	if !errors.As(retainedErr, &retained) || !errors.Is(retainedErr, joined) {
		t.Fatal("lost whole joined child ownership")
	}
	before := fault.Attempts
	failed := retained.Cleanup()
	if failed == nil || fault.Attempts != before+1 || resources.store == nil {
		t.Fatal("explicit cleanup retried duplicate failed child or released parent")
	}
	store.SetFaultInjector(nil)
	if closeErr := leases[0].Release(); closeErr != nil {
		t.Fatal(closeErr)
	}
	borrowed := &CleanupError{owner: &Resources{store: store, childOwner: leases[0]}, cause: joined}
	if borrowed.RetainedStore() != store {
		t.Fatal("settled first child hid another pending Store borrower")
	}
	if cleanupErr := retained.Cleanup(); cleanupErr != nil {
		t.Fatal(cleanupErr)
	}
	if leases[0].CleanupPending() || leases[1].CleanupPending() || retained.RetainedStore() != nil {
		t.Fatal("explicit workspace cleanup left a joined sibling behind")
	}
}

func joinedWorkspaceAdmissionFailure(t *testing.T) (*Resources, error) {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	resources := &Resources{store: fixture.Store}
	var admission *workspaceadmission.Admission
	t.Cleanup(func() {
		fixture.Store.SetFaultInjector(nil)
		if closeErr := errors.Join(admission.Close(), resources.close()); closeErr != nil {
			t.Error(closeErr)
		}
	})
	var err error
	admission, _, err = workspaceadmission.PrepareDispatchContext(t.Context(), workspacedispatch.DispatchRequest{
		WorkspaceID: fixture.Resource.Request().WorkspaceID, RunnerOwnership: metarecord.RunnerOwnershipManaged,
	}, workspacesubmission.OperationOptions{Environment: []string{}, Runtime: &checkpointAdmissionProbe{store: fixture.Store}}, fixture.Store,
		"dddddddddddddddddddddddddddddddd", fixture.Resource.Request().SourceCwd, []byte("work"))
	if admission == nil || !errors.Is(err, errCheckpointAdmissionProbe) {
		t.Fatalf("missing real admission: %v", err)
	}
	fixture.Store.SetFaultInjector(&cleanupfixture.JoinedCleanupFault{Name: ".lifetime-owner.lock", Cause: errors.New("admission close failed")})
	return resources, admission.Close()
}

func TestJoinedWorkspaceAdmissionRetainsWholeCause(t *testing.T) {
	historicalResources, historical := joinedWorkspaceAdmissionFailure(t)
	historicalResources.store.SetFaultInjector(nil)
	var historicalOwner *workspaceadmission.AdmissionCleanupError
	if !errors.As(historical, &historicalOwner) {
		t.Fatal("missing historical admission owner")
	}
	if err := historicalOwner.Admission().Close(); err != nil {
		t.Fatal(err)
	}
	resources, pending := joinedWorkspaceAdmissionFailure(t)
	sibling := errors.New("other joined failure")
	joined := errors.Join(historical, fmt.Errorf("pending: %w", pending), sibling)
	retainedErr := resources.CloseAfter(joined)
	var retained *CleanupError
	if !errors.As(retainedErr, &retained) || !errors.Is(retainedErr, joined) || !errors.Is(retainedErr, sibling) || resources.store == nil {
		t.Fatal("settled admission hid pending sibling or original joined cause was lost")
	}
	resources.store.SetFaultInjector(nil)
	if err := retained.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if retained.RetainedStore() != nil {
		t.Fatal("settled admission still retained Store")
	}
}
