package taskdir

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// OpenRemoteReferenceContext opens origin bookkeeping, never an executable task.
// The remote coordinator owns record values; this store owns their durability.
func (s *Store) OpenRemoteReferenceContext(ctx context.Context, id string, create bool) (*ControlDir, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	return s.openControlDirContext(ctx, filepath.Join(s.Root, "remote-refs", id), create)
}

// RemoteReferenceExists reports whether this origin has any entry for a remote
// task. An entry that is damaged or unfinished exists.
func (s *Store) RemoteReferenceExists(id string) (bool, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return false, err
	}
	exists, err := s.entryExists(filepath.Join(s.Root, "remote-refs", id))
	if task.RecordAbsent(err) {
		// The directory of all references is absent.
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("observe remote reference %s: %w", id, err)
	}
	return exists, nil
}

// OpenRemoteCaptureContext opens post-closure capture receipts for one task.
func (s *Store) OpenRemoteCaptureContext(ctx context.Context, id string, create bool) (*ControlDir, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	return s.openControlDirContext(ctx, filepath.Join(s.Root, "remote-captures", id), create)
}

// OpenRemoteTrustContext serializes explicit Delegate-owned host enrollment.
func (s *Store) OpenRemoteTrustContext(ctx context.Context, create bool) (*ControlDir, error) {
	return s.openControlDirContext(ctx, filepath.Join(s.Root, "remote-trust"), create)
}

// OpenRemoteInputJournalContext owns destination byte staging independently of
// origin references, including self-SSH requests using the same execution root.
func (s *Store) OpenRemoteInputJournalContext(ctx context.Context, id string, create bool) (*ControlDir, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	return s.openControlDirContext(ctx, filepath.Join(s.Root, "remote-inputs", id), create)
}
