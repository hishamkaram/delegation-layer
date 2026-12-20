package taskdir

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/connectorselect"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// BorrowConnectorControlSelectionContext retains only the root guard, including
// for an absent task. A hash is a comparison guard, never proof of project
// authority: callers must match existing evidence before controlling a task.
func (s *Store) BorrowConnectorControlSelectionContext(ctx context.Context, rootToken, projectToken, projectSHA256 string) (*ConnectorControlGuard, error) {
	if err := connectorselect.ValidateProject(projectToken, projectSHA256); err != nil {
		return nil, err
	}
	guard := &ConnectorControlGuard{store: s, rootToken: rootToken}
	if err := guard.Validate(ctx); err != nil {
		return nil, err
	}
	return guard, nil
}

func (r *ReadOnlyStore) BorrowConnectorControlSelectionContext(ctx context.Context, rootToken, projectToken, projectSHA256 string) (*ConnectorControlGuard, error) {
	return r.store.BorrowConnectorControlSelectionContext(ctx, rootToken, projectToken, projectSHA256)
}

// BorrowConnectorTaskControlContext compares the saved request for an
// observation. It grants no mutation authority and issues no proof.
func (s *Store) BorrowConnectorTaskControlContext(ctx context.Context, id string, selection connectorselect.TaskSelection) (*ConnectorControlGuard, error) {
	guard, _, err := s.borrowConnectorTaskControlContext(ctx, id, selection, false)
	return guard, err
}

// BorrowConnectorTaskMutationContext proves a refusal based on saved bytes.
// A match returns the same frozen identity for recovery. The action still
// owns the proof after its last read, before acting on those records.
func (s *Store) BorrowConnectorTaskMutationContext(ctx context.Context, id string, selection connectorselect.TaskSelection) (*ConnectorControlGuard, *RecordedTaskIdentity, error) {
	return s.borrowConnectorTaskControlContext(ctx, id, selection, true)
}

func (s *Store) borrowConnectorTaskControlContext(ctx context.Context, id string, selection connectorselect.TaskSelection, acting bool) (*ConnectorControlGuard, *RecordedTaskIdentity, error) {
	if err := selection.Validate(); err != nil {
		return nil, nil, err
	}
	guard, err := s.BorrowConnectorControlSelectionContext(ctx, selection.RootToken, selection.ProjectToken, selection.ProjectSHA256)
	if err != nil {
		return nil, nil, err
	}
	td, err := s.recordedTaskDirectory(id)
	if err != nil {
		return nil, nil, err
	}
	identity, err := td.matchConnectorSelection(ctx, selection)
	if err != nil {
		if !acting {
			return nil, nil, err
		}
		err = td.ProvePreparedRefusal(err)
	}
	if err = prooferr.JoinOutcome(err, guard.Validate(ctx)); err != nil {
		return nil, nil, err
	}
	return guard, identity, nil
}

func (td *TaskDir) matchConnectorSelection(ctx context.Context, selection connectorselect.TaskSelection) (*RecordedTaskIdentity, error) {
	identity, err := td.recordedTaskIdentityContext(ctx)
	if err != nil {
		return nil, err
	}
	receipt, err := identity.ConnectorReceipt()
	if err != nil {
		return nil, err
	}
	if err = selection.MatchReceipt(*receipt); err != nil {
		return nil, err
	}
	return identity, nil
}

func (r *ReadOnlyStore) BorrowConnectorTaskControlContext(ctx context.Context, id string, selection connectorselect.TaskSelection) (*ConnectorControlGuard, error) {
	return r.store.BorrowConnectorTaskControlContext(ctx, id, selection)
}
