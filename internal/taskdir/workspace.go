package taskdir

import (
	"context"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/workspacepath"
)

// StateRoot returns the root owning this pinned control directory.
func (d *ControlDir) StateRoot() string { return d.store.Root }

// OpenWorkspaceRegistry opens the root-owned workspace identity inventory.
// The application owns its record schemas and transition decisions.
func (s *Store) OpenWorkspaceRegistry(ctx context.Context, create bool) (*ControlDir, error) {
	return s.openControlDirContext(ctx, filepath.Join(s.Root, "workspace-registry"), create)
}

// OpenWorkspace opens one workspace resource journal, independent of tasks.
func (s *Store) OpenWorkspace(ctx context.Context, id string, create bool) (*ControlDir, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	return s.openControlDirContext(ctx, filepath.Join(s.Root, "workspaces", id), create)
}

// ReadWorkspaceRequestBytes observes only the committed bounded resource
// request. The workspace owner decodes and validates its schema and identity;
// this method grants no journal lock, initialization or mutation capability.
func (r *ReadOnlyStore) ReadWorkspaceRequestBytes(ctx context.Context, id string) ([]byte, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return nil, err
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	return r.store.readBytesContext(ctx, filepath.Join(r.store.Root, "workspaces", id, "request.json"), controlrecord.MaxControlRecordSize)
}

// OpenWorkspaceOperation opens one finite workspace operation journal. Native
// lifecycle records share the existing control-directory durability protocol.
func (s *Store) OpenWorkspaceOperation(ctx context.Context, id string, create bool) (*ControlDir, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	return s.openControlDirContext(ctx, filepath.Join(s.Root, workspacepath.OperationsDirectory, id), create)
}

// TryOpenWorkspaceOperation opens an existing operation without creating its
// directory or locks and without waiting for a maintenance owner.
func (s *Store) TryOpenWorkspaceOperation(ctx context.Context, id string) (*ControlDir, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	return s.tryOpenControlDirContext(ctx, filepath.Join(s.Root, workspacepath.OperationsDirectory, id))
}
