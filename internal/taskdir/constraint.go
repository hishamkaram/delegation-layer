package taskdir

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/connectorfacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfeatures"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
)

func (s *Store) requirePathConnectorEnabled(ctx context.Context) error {
	if err := s.RequireWorkspaceConnectorEnabled(ctx); err != nil {
		return err
	}
	features, err := s.ConnectorFeaturesContext(ctx)
	if err != nil {
		return err
	}
	if !connectorfeatures.Path(features) {
		return ErrConnectorDisabled
	}
	return nil
}

func (s *Store) RequireWorkspaceConnectorEnabled(ctx context.Context) error {
	if err := s.RequireConnectorEnabled(ctx); err != nil {
		return err
	}
	features, err := s.ConnectorFeaturesContext(ctx)
	if err != nil {
		return err
	}
	if !connectorfeatures.Workspace(features) {
		return ErrConnectorDisabled
	}
	return nil
}

func (r *ReadOnlyStore) InspectWorkspaceConnectorContext(ctx context.Context, constraint *taskconnector.WorkspaceConstraint) (result connectorfacts.ConnectorContextObservation, resultErr error) {
	result, err := r.InspectConnectorContext(ctx, "")
	if err != nil {
		return result, err
	}
	if err = r.store.RequireWorkspaceConnectorEnabled(ctx); err != nil {
		return result, err
	}
	selection, err := projectdir.OpenWorkspace(ctx, constraint)
	if err != nil {
		return result, err
	}
	defer func() { resultErr = errors.Join(resultErr, selection.Close()) }()
	if selection.Approved().IsPath() {
		if err = r.store.requirePathConnectorEnabled(ctx); err != nil {
			return result, err
		}
	}
	result.ProjectToken, resultErr = projecttoken.Encode(selection.Approved())
	result.WorkspaceConstraint = constraint.Clone()
	return result, resultErr
}

func (s *Store) RequireWorkspaceConnectorContext(ctx context.Context, root, project, cwd string, constraint *taskconnector.WorkspaceConstraint) (*taskconnector.ConnectorContext, error) {
	return s.requireConnectorContext(ctx, root, project, cwd, constraint)
}

func (r *ReadOnlyStore) RequireWorkspaceConnectorContext(ctx context.Context, root, project string, constraint *taskconnector.WorkspaceConstraint) (*taskconnector.ConnectorContext, error) {
	identity, err := projecttoken.Parse(project)
	if err != nil {
		return nil, err
	}
	return r.store.requireConnectorContext(ctx, root, project, identity.Path, constraint)
}

func (s *Store) RetainWorkspaceConnectorContext(ctx context.Context, root, project string, constraint *taskconnector.WorkspaceConstraint) (*ConnectorContextLease, error) {
	return s.retainConnectorContext(ctx, root, project, constraint)
}

func (s *Store) retainWorkspaceConnectorContext(ctx context.Context, root, project string, constraint *taskconnector.WorkspaceConstraint) (*ConnectorContextLease, error) {
	if err := s.RequireWorkspaceConnectorEnabled(ctx); err != nil {
		return nil, err
	}
	actualRoot, err := s.RootTokenContext(ctx)
	if err != nil {
		return nil, err
	}
	if actualRoot != root {
		return nil, taskfault.ErrIdentityMismatch
	}
	selection, err := projectdir.OpenWorkspace(ctx, constraint)
	if err != nil {
		return nil, err
	}
	token, err := projecttoken.Encode(selection.Approved())
	if err != nil || token != project {
		return nil, prooferr.Classify(taskfault.ErrIdentityMismatch, err, selection.Close())
	}
	binding := taskconnector.ConnectorContext{RootToken: root, Project: selection.Approved(), WorkspaceConstraint: constraint.Clone()}
	lease := &ConnectorContextLease{store: s, binding: binding, selection: selection}
	if err = lease.Validate(ctx); err != nil {
		return nil, errors.Join(err, lease.Close())
	}
	return lease, nil
}

func (s *Store) retainPathConnectorContext(ctx context.Context, root string, project taskdirectory.DirectoryIdentity, workspace *taskconnector.WorkspaceConstraint) (*ConnectorContextLease, error) {
	if err := s.requirePathConnectorEnabled(ctx); err != nil {
		return nil, err
	}
	actualRoot, err := s.RootTokenContext(ctx)
	if err != nil {
		return nil, err
	}
	if actualRoot != root {
		return nil, taskfault.ErrIdentityMismatch
	}
	binding := taskconnector.ConnectorContext{RootToken: root, Project: project, WorkspaceConstraint: workspace.Clone()}
	selection, err := projectdir.OpenPath(ctx, binding)
	if err != nil {
		return nil, err
	}
	lease := &ConnectorContextLease{store: s, binding: binding, selection: selection}
	if err = lease.Validate(ctx); err != nil {
		return nil, errors.Join(err, lease.Close())
	}
	return lease, nil
}
