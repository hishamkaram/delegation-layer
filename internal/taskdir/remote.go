package taskdir

import (
	"context"
	"path/filepath"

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
