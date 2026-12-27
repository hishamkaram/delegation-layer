package capturescenario

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/operationproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pathproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/responseclock"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacecommand"
	workspacecapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"

	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

// A resource report can contain the very capture whose operation verdict
// failed proof. Neither the nested receipt nor its flat artifacts are safe
// to show, whichever of the two acting reads failed.
func UncertainStatusWithholdsSameCapture(t *testing.T, bind workspacecase.Bind) {
	fixture, _, capture, deps := Closed(t)
	ctx := t.Context()
	options := bind(deps)
	if err := workspacecapture.ReconcileUse(ctx, fixture.Store, fixture.Resource, options); err != nil {
		t.Fatal(err)
	}
	args := commandinput.Values{WorkspaceOptions: commandinput.WorkspaceOptions{WorkspaceAction: "status", WorkspaceID: capture.WorkspaceID, WorkspaceOperationID: capture.OperationID}}
	for _, stage := range []string{"action", "response"} {
		t.Run(stage, func(t *testing.T) {
			operationproof.RequireWithheld(t, observeCaptureStatus(t, fixture, args, options, stage), capture.WorkspaceID, capture.OperationID)
		})
	}
	retry := observeCaptureStatus(t, fixture, args, options, "")
	view := retry.Response.Workspace
	if retry.Err != nil || retry.Code != 0 || view == nil || view.Capture == nil || view.Capture.OperationID != capture.OperationID ||
		view.Operation == nil || view.Operation.Status != "succeeded" || len(view.Artifacts) != 2 {
		t.Fatalf("proven retry = %+v, %v, want capture, successful operation and both artifacts", view, retry.Err)
	}
}

func observeCaptureStatus(t *testing.T, fixture *recoveryfixture.RecoveryFixture, args commandinput.Values, options workspacesubmission.OperationOptions, failAt string) commandcapture.Result {
	t.Helper()
	ctx := t.Context()
	fault := pathproof.Result(args.WorkspaceOperationID)
	previous := fixture.Store.FaultInjector()
	defer fixture.Store.SetFaultInjector(previous)
	if failAt == "action" {
		fixture.Store.SetFaultInjector(fault)
	}
	ack, err := workspacecommand.Action(ctx, args, fixture.Store, fixture.Resource, options, 0)
	if failAt == "response" {
		if err != nil {
			t.Fatal(err)
		}
		fixture.Store.SetFaultInjector(fault)
	}
	result := responseclock.Run(t, func() commandcapture.Result {
		return commandcapture.Of(workspacecommand.ActionResponse(ctx, fixture.Store, fixture.Resource, "status", false, ack, controlresponse.New("workspace"), err))
	})
	if failAt != "" && fault.Barriers.Load() != 1 {
		t.Fatalf("%s reached %d acceptance result barriers, want exactly one", failAt, fault.Barriers.Load())
	}
	return result
}
