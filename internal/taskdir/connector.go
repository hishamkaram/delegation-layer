package taskdir

// Connector storage stays owner-local: it depends on Store's retained root,
// canonical staging, maintenance and task-owner exclusion. Exporting those
// authorities to a helper package would create a competing mutation boundary.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrootbinding "github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/connectorfacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfeatures"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootbinding"

	"golang.org/x/sys/unix"
)

var (
	ErrConnectorDisabled = errors.New("connector contract requires explicit offline root upgrade")
	ErrNamespaceRefused  = prooferr.NewVerdict("task ID is permanently refused")
	ErrOriginClosed      = prooferr.NewVerdict("origin admission generation is closed or superseded; creation not attempted")
)

func (s *Store) RootTokenContext(ctx context.Context) (string, error) {
	pin, err := s.PinRootContext(ctx)
	if err != nil {
		return "", err
	}
	record, _, err := s.readRootContextRecord(ctx)
	if err != nil {
		return "", err
	}
	coordinates := rootbinding.Coordinates(pin)
	if binding := record.ContextBinding; binding != nil {
		// Explicit repair accepts exactly the live coordinates. The volume
		// record still guards the directory and the original drain subject.
		if binding.Root != pin.Root() || binding.Accepted != coordinates {
			return "", fmt.Errorf("%w: root context requires explicit physical reconciliation", taskfault.ErrIdentityMismatch)
		}
		current, pinErr := s.PinRootContext(ctx)
		if pinErr != nil {
			return "", pinErr
		}
		if !current.Equal(pin) {
			return "", taskfault.ErrIdentityMismatch
		}
		coordinates = binding.Origin
	} else {
		coordinates.Device = pin.UpgradeDevice()
	}
	return taskrootbinding.ConnectorRootToken(pin.RootID(), coordinates)
}

// RootTokenMismatchError refuses a caller whose expected root token names
// another state root than the opened one.
type RootTokenMismatchError struct{}

func (*RootTokenMismatchError) Error() string {
	return "the state root is not the one that the expected root token names"
}
func (*RootTokenMismatchError) Unwrap() error { return taskfault.ErrIdentityMismatch }

// ConnectorControlGuard borrows the Store's physical root custody. It owns no
// project handle: saved task evidence and cancellation outlive the workspace.
// The caller must validate before acknowledgment, then close its owning Store.
type ConnectorControlGuard struct {
	store     *Store
	rootToken string
}

func (g *ConnectorControlGuard) Validate(ctx context.Context) error {
	if err := g.store.RequireConnectorEnabled(ctx); err != nil {
		return err
	}
	root, err := g.store.RootTokenContext(ctx)
	if err != nil {
		return err
	}
	if root != g.rootToken {
		return &RootTokenMismatchError{}
	}
	return ctx.Err()
}

func (s *Store) BorrowConnectorControlContext(ctx context.Context, rootToken, projectToken string) (*ConnectorControlGuard, error) {
	return s.BorrowConnectorControlSelectionContext(ctx, rootToken, projectToken, "")
}

func (r *ReadOnlyStore) BorrowConnectorControlContext(ctx context.Context, rootToken, projectToken string) (*ConnectorControlGuard, error) {
	return r.store.BorrowConnectorControlContext(ctx, rootToken, projectToken)
}

func (r *ReadOnlyStore) RequireConnectorContext(ctx context.Context, expectedRoot, expectedProject string) (*taskconnector.ConnectorContext, error) {
	project, err := projectdir.ResolveToken(ctx, expectedProject)
	if err != nil {
		return nil, err
	}
	return r.store.RequireConnectorContext(ctx, expectedRoot, expectedProject, project.Path)
}

func (s *Store) RequireConnectorContext(ctx context.Context, expectedRoot, expectedProject, cwd string) (*taskconnector.ConnectorContext, error) {
	return s.requireConnectorContext(ctx, expectedRoot, expectedProject, cwd, nil)
}

func (s *Store) requireConnectorContext(ctx context.Context, expectedRoot, expectedProject, cwd string, workspace *taskconnector.WorkspaceConstraint) (_ *taskconnector.ConnectorContext, resultErr error) {
	if err := s.RequireConnectorEnabled(ctx); err != nil {
		return nil, err
	}
	project, err := projecttoken.Parse(expectedProject)
	if err != nil {
		return nil, err
	}
	if project.IsPath() {
		if err = s.requirePathConnectorEnabled(ctx); err != nil {
			return nil, err
		}
	}
	root, err := s.RootTokenContext(ctx)
	if err != nil {
		return nil, err
	}
	actual, err := projectdir.Observe(ctx, cwd)
	if err != nil {
		return nil, err
	}
	if !project.MatchesObservation(actual) {
		return nil, taskfault.ErrIdentityMismatch
	}
	if workspace != nil {
		if err = s.RequireWorkspaceConnectorEnabled(ctx); err != nil {
			return nil, err
		}
		selection, selectErr := projectdir.OpenWorkspace(ctx, workspace)
		if selectErr != nil {
			return nil, selectErr
		}
		defer func() { resultErr = errors.Join(resultErr, selection.Close()) }()
		if project != selection.Approved() {
			return nil, taskfault.ErrIdentityMismatch
		}
	}
	if root != expectedRoot {
		return nil, &RootTokenMismatchError{}
	}
	return &taskconnector.ConnectorContext{RootToken: root, Project: project, WorkspaceConstraint: workspace.Clone()}, nil
}

func (s *Store) RequireConnectorEnabled(ctx context.Context) error {
	record, err := readStoreRootRecord(ctx, s)
	if err != nil {
		return err
	}
	if !connectorfeatures.Namespace(record.RequiredFeatures) {
		return ErrConnectorDisabled
	}
	return s.verifyNamespaceMutationLock(ctx)
}

// ConnectorFeaturesContext returns the actual root's immutable feature projection.
func (s *Store) ConnectorFeaturesContext(ctx context.Context) ([]string, error) {
	record, err := readStoreRootRecord(ctx, s)
	if err != nil {
		return nil, err
	}
	if connectorfeatures.Mutation(record.RequiredFeatures) {
		if err = s.verifyNamespaceMutationLock(ctx); err != nil {
			return nil, err
		}
	}
	return append([]string{}, record.RequiredFeatures...), nil
}

func (r *ReadOnlyStore) ConnectorFeaturesContext(ctx context.Context) ([]string, error) {
	return r.store.ConnectorFeaturesContext(ctx)
}

func (r *ReadOnlyStore) InspectConnectorContext(ctx context.Context, cwd string) (connectorfacts.ConnectorContextObservation, error) {
	result := connectorfacts.New()
	features, err := r.store.ConnectorFeaturesContext(ctx)
	if err != nil {
		return result, err
	}
	result.Features = features
	result.RootToken, err = r.store.RootTokenContext(ctx)
	if err != nil || cwd == "" {
		return result, err
	}
	project, err := projectdir.Observe(ctx, cwd)
	if err != nil {
		return result, err
	}
	result.ProjectToken, err = projecttoken.Encode(project)
	return result, err
}

// EnableConnectorContext is a one-way offline operator transition. The boolean
// attests external process/service closure; this method cannot prove that closure.
func (s *Store) EnableConnectorContext(ctx context.Context, offlineCutoverConfirmed bool) error {
	return s.EnableWorkspaceConnectorContext(ctx, offlineCutoverConfirmed, false)
}

func (s *Store) EnableWorkspaceConnectorContext(ctx context.Context, offlineCutoverConfirmed, workspace bool, devicePath ...bool) (resultErr error) {
	if !offlineCutoverConfirmed {
		return errors.New("offline cutover attestation required: stop/drain old writers and frontends first")
	}
	if err := s.maintLock.LockEXNonblockingContext(ctx); err != nil {
		return err
	}
	defer s.finishConnectorMaintenance(&resultErr)
	if _, err := s.PinRootContext(ctx); err != nil {
		return err
	}
	record, err := readStoreRootRecord(ctx, s)
	if err != nil {
		return err
	}
	changed, err := s.prepareConnectorFeaturesContext(ctx, record)
	if err != nil {
		return err
	}
	if connectorfeatures.ActivateSelection(record, workspace, devicePath) {
		changed = true
	}
	if !changed {
		return s.acknowledgeDirectory(s.Root)
	}
	data, err := recordcodec.MarshalControl(record)
	if err != nil {
		return err
	}
	id, err := randomid.NewRandomID()
	if err != nil {
		return err
	}
	name := "root-upgrade." + id + ".json"
	_, cleanupErr, writeErr := s.stageReaderOwnedContext(ctx, s.Root, name, bytes.NewReader(data), s.faultInjector)
	if err = errors.Join(writeErr, cleanupErr); err != nil {
		return err
	}
	parent, err := s.openDir(s.Root)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, parent.Close()) }()
	if err = unix.Renameat(int(parent.Fd()), name, int(parent.Fd()), "root.json"); err != nil {
		return err
	}
	if err = s.barrierDir(s.Root); err != nil {
		return recordfault.Barrier("root upgrade", err)
	}
	return s.RequireConnectorEnabled(ctx)
}

func (s *Store) validateConnectorRecordContext(ctx context.Context, req *taskspec.TaskRecord) error {
	if req.ConnectorContext == nil {
		return nil
	}
	if req.ConnectorContext.DevicePath != nil {
		if err := s.requireDevicePathConnectorEnabled(ctx); err != nil {
			return err
		}
	}
	expected, err := projecttoken.Encode(req.ConnectorContext.Project)
	if err != nil {
		return err
	}
	_, err = s.requireConnectorContext(ctx, req.ConnectorContext.RootToken, expected, req.CanonicalCwd, req.ConnectorContext.WorkspaceConstraint)
	return err
}

// ConnectorContextLease retains the project directory and store root through
// a guarded operation. Validation is repeated immediately before acknowledgment.
// The caller owns Close before closing its Store/ReadOnlyStore.
type ConnectorContextLease struct {
	store     *Store
	binding   taskconnector.ConnectorContext
	selection *projectdir.Selection
}

func (l *ConnectorContextLease) Binding() taskconnector.ConnectorContext { return *l.binding.Clone() }

func (l *ConnectorContextLease) Validate(ctx context.Context) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if l.binding.Project.IsPath() {
		return l.validatePath(ctx)
	}
	return l.validatePhysical(ctx)
}

func (l *ConnectorContextLease) validatePhysical(ctx context.Context) error {
	if l.selection.Constrained() {
		if err := l.store.RequireWorkspaceConnectorEnabled(ctx); err != nil {
			return err
		}
		if err := l.selection.Validate(ctx); err != nil {
			return err
		}
	}
	root, err := l.store.RootTokenContext(ctx)
	if err != nil {
		return err
	}
	if root != l.binding.RootToken {
		return &RootTokenMismatchError{}
	}
	return l.selection.ValidatePhysical(ctx, l.binding.Project)
}

func (l *ConnectorContextLease) validatePath(ctx context.Context) error {
	if l.binding.DevicePath != nil {
		if err := l.store.requireDevicePathConnectorEnabled(ctx); err != nil {
			return err
		}
	}
	if err := l.store.requirePathConnectorEnabled(ctx); err != nil {
		return err
	}
	root, err := l.store.RootTokenContext(ctx)
	if err != nil {
		return err
	}
	if root != l.binding.RootToken {
		return &RootTokenMismatchError{}
	}
	if l.selection == nil {
		return taskfault.ErrIdentityMismatch
	}
	return l.selection.Validate(ctx)
}

func (l *ConnectorContextLease) Close() error { return l.selection.Close() }

func (s *Store) RetainConnectorContext(ctx context.Context, rootToken, projectToken string) (*ConnectorContextLease, error) {
	return s.retainConnectorContext(ctx, rootToken, projectToken, nil)
}

func (s *Store) retainConnectorContext(ctx context.Context, rootToken, projectToken string, workspace *taskconnector.WorkspaceConstraint) (*ConnectorContextLease, error) {
	identity, err := projecttoken.Parse(projectToken)
	if err != nil {
		return nil, err
	}
	if identity.IsPath() {
		return s.retainPathConnectorContext(ctx, rootToken, identity, workspace)
	}
	if workspace != nil {
		return s.retainWorkspaceConnectorContext(ctx, rootToken, projectToken, workspace)
	}
	project, err := projectdir.ResolveToken(ctx, projectToken)
	if err != nil {
		return nil, err
	}
	binding, err := s.RequireConnectorContext(ctx, rootToken, projectToken, project.Path)
	if err != nil {
		return nil, err
	}
	selection, err := projectdir.OpenPhysical(project)
	if err != nil {
		return nil, err
	}
	lease := &ConnectorContextLease{store: s, selection: selection, binding: *binding}
	if err = lease.Validate(ctx); err != nil {
		return nil, errors.Join(err, lease.Close())
	}
	return lease, nil
}

func (r *ReadOnlyStore) RetainConnectorContext(ctx context.Context, rootToken, projectToken string) (*ConnectorContextLease, error) {
	return r.store.RetainConnectorContext(ctx, rootToken, projectToken)
}

// withBorrowedConnectorStoreContext lends existing lock/root authority only.
// Each operation owns its maintenance mode and retains failed dependent cleanup.
func (r *ReadOnlyStore) withBorrowedConnectorStoreContext(ctx context.Context, operation func(*Store) error) (resultErr error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return err
	}
	borrowed, err := r.borrowMaintenance(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if CleanupRetainsStore(resultErr, borrowed) {
			r.proofCleanup = &readOnlyProofCleanup{store: borrowed, cause: resultErr}
			return
		}
		resultErr = errors.Join(resultErr, borrowed.maintLock.CloseIdle())
	}()
	return operation(borrowed)
}

// prepareConnectorFeaturesContext initializes durable authority before changing
// the in-memory root record. Only offline enable publishes that record.
func (s *Store) prepareConnectorFeaturesContext(ctx context.Context, record *rootrecord.RootRecord) (bool, error) {
	mutationEnabled := connectorfeatures.Mutation(record.RequiredFeatures)
	if mutationEnabled {
		if err := s.verifyNamespaceMutationLock(ctx); err != nil {
			return false, err
		}
	} else {
		lock, err := s.openLock(filepath.Join(s.Root, namespaceMutationLockName), filelease.LockLevelNone)
		if err != nil {
			return false, err
		}
		if err = errors.Join(lock.CloseIdle(), s.barrierDir(s.Root)); err != nil {
			return false, err
		}
	}
	return connectorfeatures.ActivateNamespace(record, mutationEnabled), nil
}
