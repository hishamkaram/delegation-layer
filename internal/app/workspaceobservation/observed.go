package workspaceobservation

import (
	"context"
	"errors"
	"os"
	"time"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	"github.com/hishamkaram/delegation-layer/internal/app/storecustody"

	"github.com/hishamkaram/delegation-layer/internal/app/workspaceuse"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

func Fill(parent context.Context, store *taskdir.Store, td *taskdir.TaskDir, envelope *controlresponse.Envelope, wake func(context.Context) error, retained func(error)) {
	request, _, err := td.PreparedRecords()
	if err != nil {
		return
	}
	envelope.Team = request.Team.Clone()
	if request.Workspace == nil {
		return
	}
	response := workspacedescription.Description{ID: request.Workspace.ID, Isolation: "git-worktree", State: "unreadable", ReasonCode: "workspace_observation_failed", NextAction: "stop_and_report", EvidenceState: "unknown"}
	envelope.Workspace = &response
	wakeContext, finishWake := context.WithTimeout(parent, time.Second)
	wakeErr := wake(wakeContext)
	finishWake()
	if storecustody.Retained(wakeErr, store) {
		retained(wakeErr)
	}
	if wakeErr != nil && !workspacepending.PendingError(wakeErr) && !workspaceuse.Retryable(wakeErr) {
		envelope.Workspace.ReasonCode = Reason("wake", wakeErr)
		return
	}
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	resource, err := workspaceresource.LoadResourceReport(ctx, store, request.Workspace.ID)
	if err != nil {
		ProjectFailure(ctx, "load", err, envelope.Workspace)
		return
	}
	description, describeErr := workspacedescription.DescribeTask(ctx, resource, *request)
	closeErr := resource.Close()
	if err = errors.Join(describeErr, closeErr); err != nil {
		ProjectFailure(ctx, "describe", err, envelope.Workspace)
		return
	}
	envelope.Workspace = &description
	continuation := envelope.Continuation
	if continuation != nil && continuation.Resumable && description.State != "retained" {
		continuation.Resumable, continuation.ContinueCommand = false, ""
		continuation.Reason = "managed workspace is " + description.State
	}
}

// A failed load or description is unreadable unless it is only this
// observer's expired view. That view observed nothing about the workspace, so
// it stays undetermined and leaves every task fact and continuation unchanged.
func ProjectFailure(ctx context.Context, stage string, err error, view *workspacedescription.Description) {
	view.ReasonCode = Reason(stage, err)
	if workspaceuse.Expired(ctx, err) {
		view.State, view.NextAction = "undetermined", "watch_workspace"
	}
}

// Expose the concrete observation boundary and typed cause without copying
// filesystem paths, record contents, credentials or arbitrary error text.
func Reason(stage string, err error) string {
	cause := "failed"
	switch {
	case prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch), prooferr.DecisionIs(err, workspace.ErrIdentity):
		cause = "identity_mismatch"
	case prooferr.DecisionIs(err, task.ErrEvidenceFault):
		cause = "evidence_fault"
	case prooferr.DecisionIs(err, queueprotocol.ErrBinding):
		cause = "supervisor_binding_changed"
	case errors.Is(err, queueprotocol.ErrConfiguration):
		cause = "supervisor_configuration_invalid"
	case errors.Is(err, os.ErrPermission):
		cause = "permission_denied"
	case prooferr.DecisionIs(err, os.ErrNotExist):
		// Missing state beside the observer's deadline is still the cause.
		cause = "state_unavailable"
	case errors.Is(err, context.DeadlineExceeded):
		cause = "timed_out"
	}
	return "workspace_" + stage + "_" + cause
}
