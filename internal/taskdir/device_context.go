package taskdir

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

// ValidateNewRequestContext fences new stored byte paths and explicit device
// contexts. Saved domain values and passive reads retain their legacy rules.
func (s *Store) ValidateNewRequestContext(ctx context.Context, request task.TaskRecord) error {
	if !utf8.ValidString(request.CanonicalCwd) && (request.ConnectorContext == nil || request.ConnectorContext.DevicePath == nil || request.ConnectorContext.Project.Kind != task.BytePathDirectoryBinding) {
		return fmt.Errorf("%w: byte cwd requires explicit device path context and root activation", task.ErrUnsupportedSchema)
	}
	if request.ConnectorContext != nil && request.ConnectorContext.DevicePath != nil {
		if err := s.requireDevicePathConnectorEnabled(ctx); err != nil {
			return fmt.Errorf("device path context requires explicit context enable-connector --device-path-enabled --offline-cutover-confirmed: %w", err)
		}
	}
	return nil
}

func devicePathRequested(selection []bool) bool { return len(selection) == 1 && selection[0] }

func addDevicePathConnectorFeatures(record *task.RootRecord, selection []bool) bool {
	if !devicePathRequested(selection) || slices.Contains(record.RequiredFeatures, task.DevicePathContextFeature) {
		return false
	}
	record.RequiredFeatures = append(record.RequiredFeatures, task.DevicePathContextFeature)
	return true
}

func addConnectorSelectionFeatures(record *task.RootRecord, workspace bool, devicePath []bool) bool {
	changed := addWorkspaceConnectorFeatures(record, workspace || devicePathRequested(devicePath))
	if addDevicePathConnectorFeatures(record, devicePath) {
		changed = true
	}
	return changed
}

func (s *Store) requireDevicePathConnectorEnabled(ctx context.Context) error {
	if err := s.requirePathConnectorEnabled(ctx); err != nil {
		return err
	}
	features, err := s.ConnectorFeaturesContext(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(features, task.DevicePathContextFeature) {
		return ErrConnectorDisabled
	}
	return nil
}

func (r *ReadOnlyStore) InspectDevicePathConnectorContext(ctx context.Context, cwd string) (ConnectorContextObservation, error) {
	result, err := r.InspectConnectorContext(ctx, "")
	if err != nil {
		return result, err
	}
	if err = r.store.requireDevicePathConnectorEnabled(ctx); err != nil {
		return result, err
	}
	project, err := ObservePathProjectContext(ctx, cwd)
	if err != nil {
		return result, err
	}
	result.ProjectToken, err = ProjectToken(project)
	result.DevicePath = &task.DevicePathConstraint{Version: 1}
	return result, err
}

func (s *Store) RequireDevicePathConnectorContext(ctx context.Context, root, project, cwd string) (*task.ConnectorContext, error) {
	if err := s.requireDevicePathConnectorEnabled(ctx); err != nil {
		return nil, err
	}
	binding, err := s.requireConnectorContext(ctx, root, project, cwd, nil)
	if err != nil {
		return nil, err
	}
	if !binding.Project.IsPath() {
		return nil, task.ErrIdentityMismatch
	}
	binding.DevicePath = &task.DevicePathConstraint{Version: 1}
	return binding, nil
}

func (r *ReadOnlyStore) RequireDevicePathConnectorContext(ctx context.Context, root, project string) (*task.ConnectorContext, error) {
	identity, err := parseProjectToken(project)
	if err != nil {
		return nil, err
	}
	return r.store.RequireDevicePathConnectorContext(ctx, root, project, identity.Path)
}

func (s *Store) RetainDevicePathConnectorContext(ctx context.Context, root, project string) (*ConnectorContextLease, error) {
	if err := s.requireDevicePathConnectorEnabled(ctx); err != nil {
		return nil, err
	}
	identity, err := parseProjectToken(project)
	if err != nil {
		return nil, err
	}
	if !identity.IsPath() {
		return nil, task.ErrIdentityMismatch
	}
	lease, err := s.retainConnectorContext(ctx, root, project, nil)
	if err != nil {
		return nil, err
	}
	lease.binding.DevicePath = &task.DevicePathConstraint{Version: 1}
	if err = lease.Validate(ctx); err != nil {
		return nil, errors.Join(err, lease.Close())
	}
	return lease, nil
}

func (r *ReadOnlyStore) RetainDevicePathConnectorContext(ctx context.Context, root, project string) (*ConnectorContextLease, error) {
	return r.store.RetainDevicePathConnectorContext(ctx, root, project)
}
