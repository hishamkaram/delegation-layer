// Package verification reserves and schedules a verification command for an available workspace.
package verification

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	wscapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

func BeginVerification(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps wssubmission.OperationOptions, arguments []string, budget time.Duration) (ack wsacknowledgement.ActionAcknowledgement, resultErr error) {
	if err := wscapture.ReconcileUse(ctx, store, resource, deps); err != nil {
		return ack, err
	}
	id, err := randomid.NewTaskID()
	if err != nil {
		return ack, err
	}
	data, err := controlrecord.MarshalCanonical(struct {
		WorkspaceID string   `json:"workspace_id"`
		ID          string   `json:"id"`
		Arguments   []string `json:"arguments"`
	}{resource.Request().WorkspaceID, id, arguments})
	if err != nil {
		return ack, err
	}
	authorize := func(scheduling context.Context, operation *workspaceoperation.Operation) error {
		ack = wsacknowledgement.RequestedAction(operation.Request().OperationID)
		subject := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: ack.OperationID(), SHA256: operation.Digest()}
		reservation, reserveErr := resource.Reserve(scheduling, subject)
		if reserveErr != nil {
			return reserveErr
		}
		ack = wsacknowledgement.ConfirmedAction(ack.OperationID())
		return wscapture.RecordVerificationUse(scheduling, resource, reservation, operation)
	}
	operation, err := wssubmission.ScheduleOperation(ctx, store, resource, deps, wssubmission.OperationSpec{Purpose: "verify-" + id + ".json", Kind: workspace.OperationVerify, Subject: usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: id, SHA256: taskdigest.ComputeSHA256(data)}, Budget: budget, Arguments: arguments}, authorize)
	defer func() { resultErr = errors.Join(resultErr, wssubmission.CloseOperation(operation)) }()
	if err != nil {
		return ack, err
	}
	return ack, workspace.ErrPending
}
