package resource

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	workspacecontainer "github.com/hishamkaram/delegation-layer/internal/workspace/resource/container"
)

func (r *Resource) RecordAnchor(ctx context.Context, record registrationcontract.AnchorRecord) error {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return err
	}
	if err := workspacecontainer.ValidateAnchor(r.request, record); err != nil {
		return err
	}
	_, err := r.control.PutContext(ctx, workspacecontainer.AnchorName, record)
	return err
}

func (r *Resource) Anchor(ctx context.Context) (registrationcontract.AnchorRecord, error) {
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (registrationcontract.AnchorRecord, error) {
		var record registrationcontract.AnchorRecord
		if err := tx.Read(workspacecontainer.AnchorName, &record); err != nil {
			return record, err
		}
		if err := workspacecontainer.ValidateAnchor(r.request, record); err != nil {
			return record, err
		}
		return record, tx.Verify(workspacecontainer.AnchorName, record)
	})
}
