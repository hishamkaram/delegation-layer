package admission

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/targetabsence"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacecontainer "github.com/hishamkaram/delegation-layer/internal/workspace/resource/container"
	wsdispatch "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/dispatch"
	wscapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	wscheckout "github.com/hishamkaram/delegation-layer/internal/workspaces/checkout"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

// Admission owns one workspace resource and its use lease through dispatch
// or a resource admission check. Binding and reservation fields are task-only.
// Only this package mutates the reservation and helper binding.
type Admission struct {
	resource     *workspaceresource.Resource
	childOwners  []*taskdir.LifetimeOwnerLease
	owner        *taskdir.LifetimeOwnerLease
	reservation  usecontract.Reservation
	binding      *taskworkspace.WorkspaceBinding
	operationID  string
	storeCleanup error
	existing     bool
}

func PrepareDispatch(a wsdispatch.DispatchRequest, deps wssubmission.OperationOptions, store *taskdir.Store, id, cwd string, brief []byte) (*Admission, string, error) {
	return PrepareDispatchContext(context.Background(), a, deps, store, id, cwd, brief)
}

// PrepareDispatchContext owns a resource/use lease through preparation and
// returns every partial owner for FinishContext or Close on failure.
func PrepareDispatchContext(parent context.Context, a wsdispatch.DispatchRequest, deps wssubmission.OperationOptions, store *taskdir.Store, id, cwd string, brief []byte) (managed *Admission, effectiveCwd string, resultErr error) {
	if a.Isolation == "" && a.WorkspaceID == "" {
		return nil, cwd, wscheckout.RejectUnmanagedPath(cwd)
	}
	if err := wsdispatch.RequireManagedRunner(a); err != nil {
		return nil, "", err
	}
	if err := deps.ValidateGitEnvironment(); err != nil {
		return nil, "", err
	}
	ctx, cancel := context.WithTimeout(parent, workspace.DefaultBudget)
	defer cancel()
	budget, err := wsdispatch.ParseBudget(a.WorkspaceBudget)
	if err != nil {
		return nil, "", err
	}
	requestDigest, err := admissionDigest(store, a, id, cwd, brief, budget, nil)
	if err != nil {
		return nil, "", err
	}
	managed = &Admission{}
	managed.resource, err = openDispatchResource(ctx, store, a, id, cwd, requestDigest, budget)
	if err != nil {
		return managed, "", err
	}
	effectiveCwd, resultErr = prepareDispatchUse(ctx, a, deps, store, id, cwd, brief, budget, managed)
	return managed, effectiveCwd, resultErr
}

// prepareDispatchUse owns use-owner acquisition, immutable binding and
// reservation preparation under its resource use owner.
func prepareDispatchUse(ctx context.Context, a wsdispatch.DispatchRequest, deps wssubmission.OperationOptions, store *taskdir.Store, id, cwd string, brief []byte, budget time.Duration, managed *Admission) (string, error) {
	if a.WorkspaceID != "" && a.WorkspaceBudget == "" {
		budget = time.Duration(managed.resource.Request().BudgetNanos)
	}
	requestDigest, err := admissionDigest(store, a, id, cwd, brief, budget, managed.resource)
	if err != nil {
		return "", err
	}
	owner, err := managed.resource.AcquireUseOwner(ctx)
	managed.owner = owner
	if err != nil {
		return "", err
	}
	if err = managed.resource.BindAdmission(ctx, id, requestDigest); err != nil {
		return "", err
	}
	if binding, existingCwd, exists, lookupErr := existingDispatch(ctx, store, managed.resource, id, requestDigest); lookupErr != nil || exists {
		managed.binding, managed.existing = binding, exists
		return existingCwd, lookupErr
	}
	return reserveDispatch(ctx, a, deps, store, id, requestDigest, budget, managed)
}

// admissionDigest is the request identity its workspace recorded. A workspace is
// bound before automatic selection settles an omitted mode, so the identity of
// that task holds the ordinary form even when the picked provider then made it
// interactive. Only that saved task is recognized by the ordinary form; every
// other input must still match. A Team identity holds the raw option instead.
func admissionDigest(store *taskdir.Store, a wsdispatch.DispatchRequest, id, cwd string, brief []byte, budget time.Duration, resource *workspaceresource.Resource) (string, error) {
	digest, err := wsdispatch.DispatchDigest(a, id, cwd, brief, budget, resource)
	if err != nil || !a.Auto || !a.Config.Interactive || a.Team != nil {
		return digest, err
	}
	saved, exists, err := store.SavedRequest(id)
	if err != nil {
		return "", err
	}
	if !exists || saved.Workspace == nil || !saved.RequestedConfig.Interactive {
		return digest, nil
	}
	a.Config.Interactive = false
	unsettled, err := wsdispatch.DispatchDigest(a, id, cwd, brief, budget, resource)
	if err != nil || saved.Workspace.RequestSHA256 != unsettled {
		return digest, err
	}
	return unsettled, nil
}

func reserveDispatch(ctx context.Context, a wsdispatch.DispatchRequest, deps wssubmission.OperationOptions, store *taskdir.Store, id, requestDigest string, budget time.Duration, managed *Admission) (string, error) {
	resource := managed.resource
	if err := wscapture.ReconcileUse(ctx, store, resource, deps); err != nil {
		return "", err
	}
	reservation, err := resource.Reserve(ctx, usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: id, SHA256: requestDigest})
	if err != nil {
		return "", err
	}
	managed.reservation = reservation
	managed.binding = &taskworkspace.WorkspaceBinding{ID: resource.Request().WorkspaceID, Reservation: managed.reservation.Sequence, RequestSHA256: requestDigest, BudgetNanos: int64(budget)}
	registration, err := provisionIfNeeded(ctx, a, deps, store, managed, budget)
	if err != nil {
		return "", err
	}
	if _, err = wscheckout.RegisteredExecutionCheckout(ctx, resource); err != nil {
		return "", err
	}
	if a.HasWorkspaceBinding && a.Cwd != "" && a.Cwd != registration.CanonicalCwd {
		return "", taskfault.ErrIdentityMismatch
	}
	return registration.CanonicalCwd, nil
}

func openDispatchResource(ctx context.Context, store *taskdir.Store, a wsdispatch.DispatchRequest, id, cwd, requestDigest string, budget time.Duration) (*workspaceresource.Resource, error) {
	if a.WorkspaceID != "" {
		resource, err := workspaceresource.LoadResource(ctx, store, a.WorkspaceID)
		return resource, targetabsence.Workspace(ctx, store, a.WorkspaceID, err)
	}
	workspaceID, err := randomid.NewTaskID()
	if err != nil {
		return nil, err
	}
	return workspaceresource.EstablishResource(ctx, store, registrationcontract.ResourceRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, WorkspaceID: workspaceID, TaskID: id,
		RequestSHA256: requestDigest, SourceCwd: cwd, BaseRef: a.Base,
		Container: workspacecontainer.Path(store.Root, store.RootID), BudgetNanos: int64(budget),
	})
}

func existingDispatch(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, id, requestDigest string) (binding *taskworkspace.WorkspaceBinding, cwd string, exists bool, err error) {
	// The request record alone binds the workspace. Requiring the metadata too
	// would block the retry that completes an interrupted creation.
	request, exists, err := store.SavedRequest(id)
	if err != nil || !exists {
		return nil, "", exists, err
	}
	if request.Workspace == nil || request.Workspace.ID != resource.Request().WorkspaceID || request.Workspace.RequestSHA256 != requestDigest {
		return nil, "", true, taskfault.ErrIdentityMismatch
	}
	return request.Workspace, request.CanonicalCwd, true, ctx.Err()
}

func (m *Admission) Close() (resultErr error) {
	if m == nil {
		return nil
	}
	defer func() {
		if resultErr != nil {
			resultErr = &AdmissionCleanupError{admission: m, cause: resultErr}
		}
	}()
	if m.storeCleanupPending() {
		return m.storeCleanup
	}
	m.storeCleanup = nil
	for len(m.childOwners) != 0 {
		if err := m.childOwners[0].ReleaseWithError(nil); err != nil {
			return err
		}
		m.childOwners[0] = nil
		m.childOwners = m.childOwners[1:]
	}
	if m.owner != nil {
		if err := m.owner.ReleaseWithError(nil); err != nil {
			return err
		}
		m.owner = nil
	}
	if m.resource != nil {
		if err := m.resource.Close(); err != nil {
			return err
		}
		m.resource = nil
	}

	return nil
}

// Binding returns a detached admission record, never the owner's mutable field.
func (m *Admission) Binding() *taskworkspace.WorkspaceBinding {
	if m == nil || m.binding == nil {
		return nil
	}
	binding := *m.binding
	return &binding
}
