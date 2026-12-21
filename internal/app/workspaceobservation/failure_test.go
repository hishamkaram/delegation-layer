package workspaceobservation_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacecommand"
	"github.com/hishamkaram/delegation-layer/internal/app/workspaceobservation"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"

	"github.com/hishamkaram/delegation-layer/internal/app/workspaceuse"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

// observationFailureCase is one load or description failure under the
// observer's own context, and whether it is only that observer's expired view.
type observationFailureCase struct {
	name, stage, reason string
	ctx                 context.Context
	err                 error
	expired             bool
}

// Only the observer's own expired view whose every cause is a deadline or a
// busy lock is unobserved. A live or cancelled context, or a concrete fault
// joined with the deadline, keeps the unreadable stop report.
func TestManagedTaskWorkspaceObservationFailureRequiresOwnExpiredView(t *testing.T) {
	expired, cancelExpired := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelExpired()
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	live := t.Context()
	busy := fmt.Errorf("workspace control: %w", task.ErrLockBusy)
	storage := &fs.PathError{Op: "read", Path: "record", Err: syscall.EIO}
	closeFault := fmt.Errorf("close workspace resource: %w", storage)
	deadline := context.DeadlineExceeded
	for _, test := range []observationFailureCase{
		{name: "expired load deadline", stage: "load", reason: "workspace_load_timed_out", ctx: expired, err: deadline, expired: true},
		{name: "expired busy lock", stage: "describe", reason: "workspace_describe_failed", ctx: expired, err: busy, expired: true},
		{name: "expired deadline joined with busy close", stage: "describe", reason: "workspace_describe_timed_out", ctx: expired, err: errors.Join(deadline, busy), expired: true},
		{name: "live context deadline", stage: "load", reason: "workspace_load_timed_out", ctx: live, err: deadline},
		{name: "live context busy lock", stage: "describe", reason: "workspace_describe_failed", ctx: live, err: busy},
		{name: "cancelled context deadline", stage: "load", reason: "workspace_load_timed_out", ctx: cancelled, err: deadline},
		{name: "expired context cancellation", stage: "describe", reason: "workspace_describe_failed", ctx: expired, err: context.Canceled},
		{name: "task identity", stage: "describe", reason: "workspace_describe_identity_mismatch", ctx: expired, err: errors.Join(deadline, taskfault.ErrIdentityMismatch)},
		{name: "workspace identity", stage: "load", reason: "workspace_load_identity_mismatch", ctx: expired, err: errors.Join(deadline, workspace.ErrIdentity)},
		{name: "evidence", stage: "describe", reason: "workspace_describe_evidence_fault", ctx: expired, err: errors.Join(deadline, task.ErrEvidenceFault)},
		{name: "permission", stage: "load", reason: "workspace_load_permission_denied", ctx: expired, err: errors.Join(deadline, &fs.PathError{Op: "open", Path: "record", Err: os.ErrPermission})},
		{name: "missing state", stage: "describe", reason: "workspace_describe_state_unavailable", ctx: expired, err: errors.Join(deadline, os.ErrNotExist)},
		{name: "storage", stage: "describe", reason: "workspace_describe_timed_out", ctx: expired, err: errors.Join(deadline, storage)},
		{name: "close", stage: "describe", reason: "workspace_describe_timed_out", ctx: expired, err: errors.Join(deadline, closeFault)},
		{name: "busy close", stage: "describe", reason: "workspace_describe_failed", ctx: expired, err: errors.Join(busy, closeFault)},
	} {
		t.Run(test.name, func(t *testing.T) { requireObservationFailureProjection(t, test) })
	}
	if workspaceuse.Expired(expired, nil) {
		t.Error("an absent error was treated as an expired view")
	}
}

// requireObservationFailureProjection checks the task projection and the
// workspace command response, which share one expired-view classification.
func requireObservationFailureProjection(t *testing.T, test observationFailureCase) {
	t.Helper()
	unreadable := workspacedescription.Description{ID: strings.Repeat("e", 32), Isolation: "git-worktree", State: "unreadable", ReasonCode: "workspace_observation_failed", NextAction: "stop_and_report", EvidenceState: "unknown"}
	want := unreadable
	want.ReasonCode = test.reason
	if test.expired {
		want.State, want.NextAction = "undetermined", "watch_workspace"
	}
	got := unreadable
	workspaceobservation.ProjectFailure(test.ctx, test.stage, test.err, &got)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("task workspace projection = %+v, want %+v", got, want)
	}
	response := controlresponse.New("workspace")
	response.Workspace = &workspacedescription.Description{ID: unreadable.ID}
	result := commandcapture.Of(workspacecommand.FinishResponse(test.ctx, response, nil, test.err))
	if wantCode := map[bool]int{true: 3, false: 1}[test.expired]; result.Code != wantCode {
		t.Errorf("workspace command code = %d, want %d: %+v", result.Code, wantCode, result.Response.Workspace)
	}
}
