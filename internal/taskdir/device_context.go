package taskdir

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/devicepath"

	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/connectorfacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfeatures"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
)

// ValidateNewRequestContext fences new stored byte paths and explicit device
// contexts. Saved domain values and passive reads retain their legacy rules.
func (s *Store) ValidateNewRequestContext(ctx context.Context, request taskspec.TaskRecord) error {
	required, err := devicepath.ActivationRequired(&request)
	if err != nil {
		return err
	}
	if required {
		if err := s.requireDevicePathConnectorEnabled(ctx); err != nil {
			return fmt.Errorf("device path context requires explicit context enable-connector --device-path-enabled --offline-cutover-confirmed: %w", err)
		}
	}
	return nil
}

func (s *Store) requireDevicePathConnectorEnabled(ctx context.Context) error {
	if err := s.requirePathConnectorEnabled(ctx); err != nil {
		return err
	}
	features, err := s.ConnectorFeaturesContext(ctx)
	if err != nil {
		return err
	}
	if !connectorfeatures.DevicePath(features) {
		return ErrConnectorDisabled
	}
	return nil
}

func (r *ReadOnlyStore) InspectDevicePathConnectorContext(ctx context.Context, cwd string) (connectorfacts.ConnectorContextObservation, error) {
	result, err := r.InspectConnectorContext(ctx, "")
	if err != nil {
		return result, err
	}
	if err = r.store.requireDevicePathConnectorEnabled(ctx); err != nil {
		return result, err
	}
	project, err := projectdir.ObservePath(ctx, cwd)
	if err != nil {
		return result, err
	}
	result.ProjectToken, err = projecttoken.Encode(project)
	result.DevicePath = devicepath.Constraint()
	return result, err
}

func (s *Store) RequireDevicePathConnectorContext(ctx context.Context, root, project, cwd string) (*taskconnector.ConnectorContext, error) {
	if err := s.requireDevicePathConnectorEnabled(ctx); err != nil {
		return nil, err
	}
	binding, err := s.requireConnectorContext(ctx, root, project, cwd, nil)
	if err != nil {
		return nil, err
	}
	if !binding.Project.IsPath() {
		return nil, taskfault.ErrIdentityMismatch
	}
	binding.DevicePath = devicepath.Constraint()
	return binding, nil
}

func (r *ReadOnlyStore) RequireDevicePathConnectorContext(ctx context.Context, root, project string) (*taskconnector.ConnectorContext, error) {
	identity, err := projecttoken.Parse(project)
	if err != nil {
		return nil, err
	}
	return r.store.RequireDevicePathConnectorContext(ctx, root, project, identity.Path)
}

func (s *Store) RetainDevicePathConnectorContext(ctx context.Context, root, project string) (*ConnectorContextLease, error) {
	if err := s.requireDevicePathConnectorEnabled(ctx); err != nil {
		return nil, err
	}
	identity, err := projecttoken.Parse(project)
	if err != nil {
		return nil, err
	}
	if !identity.IsPath() {
		return nil, taskfault.ErrIdentityMismatch
	}
	lease, err := s.retainConnectorContext(ctx, root, project, nil)
	if err != nil {
		return nil, err
	}
	lease.binding.DevicePath = devicepath.Constraint()
	if err = lease.Validate(ctx); err != nil {
		return nil, errors.Join(err, lease.Close())
	}
	return lease, nil
}

func (r *ReadOnlyStore) RetainDevicePathConnectorContext(ctx context.Context, root, project string) (*ConnectorContextLease, error) {
	return r.store.RetainDevicePathConnectorContext(ctx, root, project)
}
