package workspacecommand_test

import (
	"context"
	"strings"
	"testing"
	"time"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/responseclock"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacecommand"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/forgetfixture"

	workspaceacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	workspaceforget "github.com/hishamkaram/delegation-layer/internal/workspaces/forget"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	capturefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/capture"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

func TestWorkspaceAcknowledgementSurvivesViewTimeout(t *testing.T) {
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	for _, authorized := range []bool{false, true} {
		response := controlresponse.New("workspace")
		response.Workspace = &workspacedescription.Description{ID: "fixture-workspace", NextAction: "retry_release"}
		ack := workspaceacknowledgement.ActionAcknowledgement{}
		if authorized {
			store, resource := resourcefixture.NewFinalizeFixture(t)
			capturefixture.SeedCanonicalReleaseCapture(t, resource)
			var err error
			ack, err = workspaceacknowledgement.AcknowledgeAction(t.Context(), store, resource, "release", false, "")
			if err != nil || !ack.Authorized() {
				t.Fatalf("durable release acknowledgement: %v", err)
			}
		}
		result := commandcapture.Of(workspacecommand.FinishAction(ctx, response, "release", ack, workspace.ErrPending, context.DeadlineExceeded))
		wantNext, wantReason := "retry_release", "requested_action_not_authorized"
		if authorized {
			wantNext, wantReason = "watch_workspace", ""
		}
		if result.Code != 3 || result.Response.Workspace.State != "undetermined" || result.Response.Workspace.NextAction != wantNext || result.Response.Workspace.ReasonCode != wantReason {
			t.Fatalf("view timeout changed established authorization=%v: %+v", authorized, result)
		}
	}
}

func TestWorkspaceReleaseAcknowledgementRequiresLinkedReservation(t *testing.T) {
	store, resource := resourcefixture.NewResource(t)
	subject, err := resource.RecordReleaseAction(t.Context(), releasecontract.ReleaseAction{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, ID: strings.Repeat("a", 32), BudgetNanos: int64(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if authorized, readErr := workspaceacknowledgement.ReleaseAcknowledged(t.Context(), resource, false); readErr != nil || authorized {
		t.Fatalf("unlinked release action was acknowledged: authorized=%v error=%v", authorized, readErr)
	}
	if _, err = resource.Reserve(t.Context(), subject); err != nil {
		t.Fatal(err)
	}
	result := responseclock.Run(t, func() commandcapture.Result {
		return commandcapture.Of(workspacecommand.ActionResponse(t.Context(), store, resource, "release", false, workspaceacknowledgement.ActionAcknowledgement{}, controlresponse.New("workspace"), workspace.ErrPending))
	})
	if result.Code != 3 || result.Response.Workspace.NextAction != "watch_workspace" || result.Response.Workspace.OperationID != "" {
		t.Fatalf("helperless accepted release was not acknowledged: %+v", result)
	}
}

func TestWorkspaceReleaseAcknowledgementIncludesClosedCaptureGap(t *testing.T) {
	_, resource := resourcefixture.NewFinalizeFixture(t)
	capturefixture.SeedCanonicalReleaseCapture(t, resource)
	if _, err := resource.Release(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("fixture already published release: %v", err)
	}
	if authorized, err := workspaceacknowledgement.ReleaseAcknowledged(t.Context(), resource, false); err != nil || !authorized {
		t.Fatalf("successful closed capture lost release authorization: authorized=%v error=%v", authorized, err)
	}
}

func TestWorkspaceReleaseAcknowledgementDoesNotReviveFailedCapture(t *testing.T) {
	for _, discard := range []bool{false, true} {
		_, resource := resourcefixture.NewResource(t)
		subject, err := resource.RecordReleaseAction(t.Context(), releasecontract.ReleaseAction{
			SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, ID: strings.Repeat("b", 32), BudgetNanos: int64(time.Minute), Discard: discard,
		})
		if err != nil {
			t.Fatal(err)
		}
		reservation, err := resource.Reserve(t.Context(), subject)
		if err != nil {
			t.Fatal(err)
		}
		captureID := strings.Repeat("c", 32)
		if err = resource.RecordCaptureReceipt(t.Context(), capturecontract.CaptureReceipt{
			SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: captureID, Subject: subject,
			Status: "unavailable", TerminationSHA256: taskdigest.ComputeSHA256([]byte("termination")), WorkerWaitSHA256: taskdigest.ComputeSHA256([]byte("wait")),
		}); err != nil {
			t.Fatal(err)
		}
		if err = resource.CloseReservation(t.Context(), reservation, "unavailable", captureID); err != nil {
			t.Fatal(err)
		}
		if authorized, err := workspaceacknowledgement.ReleaseAcknowledged(t.Context(), resource, discard); err != nil || authorized != discard {
			t.Fatalf("failed capture authorization=%v discard=%v error=%v", authorized, discard, err)
		}
	}
}

func TestWorkspaceAcknowledgementReadFaultDoesNotClaimNotAuthorized(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	forgetfixture.Prepare(t, fixture)
	fixture.Restart(t)
	fixture.CorruptResourceRecord(t, "forget-intent.json")
	result := responseclock.Run(t, func() commandcapture.Result {
		return commandcapture.Of(workspacecommand.ActionResponse(t.Context(), fixture.Store, fixture.Resource, "forget", false, workspaceacknowledgement.ActionAcknowledgement{}, controlresponse.New("workspace"), workspace.ErrPending))
	})
	if result.Code != 1 || result.Response.Workspace.ReasonCode == "requested_action_not_authorized" || result.Response.Workspace.NextAction == "retry_forget" {
		t.Fatalf("unreadable authorization became a negative acknowledgement: %+v", result)
	}
}

func TestWorkspaceReleaseAcknowledgementPreservesRequestedDiscard(t *testing.T) {
	store, resource := resourcefixture.NewResource(t)
	subject, err := resource.RecordReleaseAction(t.Context(), releasecontract.ReleaseAction{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID,
		ID: strings.Repeat("a", 32), BudgetNanos: int64(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = resource.Reserve(t.Context(), subject); err != nil {
		t.Fatal(err)
	}
	result := responseclock.Run(t, func() commandcapture.Result {
		return commandcapture.Of(workspacecommand.ActionResponse(t.Context(), store, resource, "release", true, workspaceacknowledgement.ActionAcknowledgement{}, controlresponse.New("workspace"), workspace.ErrBusy))
	})
	if result.Code != 3 || result.Response.Workspace.NextAction != "retry_release" || result.Response.Workspace.ReasonCode != "requested_action_not_authorized" {
		t.Fatalf("a prior nondiscard release acknowledged a new discard request: %+v", result)
	}
	if authorized, readErr := workspaceacknowledgement.ReleaseAcknowledged(t.Context(), resource, false); readErr != nil || !authorized {
		t.Fatalf("mismatching request changed original release authority: %v %v", authorized, readErr)
	}
}

func TestWorkspaceKnownAcknowledgementDoesNotRequireAnotherAuthorizationRead(t *testing.T) {
	store, resource := resourcefixture.NewResource(t)
	if _, err := workspaceforget.EnsureForgetIntent(t.Context(), store, resource, time.Minute); err != nil {
		t.Fatal(err)
	}
	ack, err := workspaceacknowledgement.AcknowledgeAction(t.Context(), store, resource, "forget", false, "")
	if err != nil || !ack.Authorized() {
		t.Fatalf("durable forget acknowledgement: %v", err)
	}
	control, err := store.OpenWorkspace(t.Context(), resource.Request().WorkspaceID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	defer func() {
		close(release)
		select {
		case lockErr := <-done:
			if lockErr != nil {
				t.Error(lockErr)
			}
		case <-time.After(hanglimit.Duration):
			t.Error("workspace lock fixture did not finish")
		}
	}()
	go func() {
		done <- control.WithLock(t.Context(), func(*taskdir.ControlTransaction) error {
			close(entered)
			<-release
			return nil
		})
	}()
	select {
	case <-entered:
	case <-time.After(hanglimit.Duration):
		t.Fatal("workspace lock fixture did not enter")
	}
	result := commandcapture.Of(workspacecommand.ActionResponse(t.Context(), store, resource, "forget", false, ack, controlresponse.New("workspace"), workspace.ErrPending))
	if result.Code != 3 || result.Response.Workspace.NextAction != "watch_workspace" || result.Response.Workspace.State != "undetermined" {
		t.Fatalf("known durable authorization was lost at a later view timeout: %+v", result)
	}
}
