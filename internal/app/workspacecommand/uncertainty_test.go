package workspacecommand_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/operationproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pathproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/responseclock"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacecommand"
	workspaceacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/proofrefusal"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func TestWorkspaceLateProofFailureInvalidatesResponse(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	operationproof.Closed(t, fixture)
	id := fixture.Resource.Request().WorkspaceID
	result := responseclock.Run(t, func() commandcapture.Result {
		return commandcapture.Of(workspacecommand.Response(t.Context(), fixture.Store, fixture.Resource, operationproof.ID, controlresponse.New("workspace"), nil))
	})
	if result.Err != nil || result.Response.Workspace == nil || result.Response.Workspace.Operation == nil || len(result.Response.Workspace.Artifacts) != 2 {
		t.Fatalf("pre-close verification result = %+v, %v", result.Response.Workspace, result.Err)
	}
	cause := errors.New("private cleanup diagnostic")
	args := commandinput.Values{WorkspaceOptions: commandinput.WorkspaceOptions{WorkspaceAction: "status", WorkspaceID: id, WorkspaceOperationID: operationproof.ID}}
	result = commandcapture.Of(workspacecommand.AfterClose(result.Response, result.Code, result.Err, args, errors.Join(prooferr.ErrUncertainDurability, cause)))
	operationproof.RequireWithheld(t, result, id, operationproof.ID)
	if !errors.Is(result.Err, cause) || strings.Contains(result.Response.Error, cause.Error()) {
		t.Fatalf("cleanup failure lost its cause or exposed private details: %v", result.Err)
	}
}

func TestWorkspaceUncertainResponseWithholdsRegistrationVerdict(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	operationproof.Closed(t, fixture)
	id := fixture.Resource.Request().WorkspaceID
	if err := os.WriteFile(filepath.Join(fixture.Store.Root, "workspaces", id, "registration.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := workspacedescription.Describe(t.Context(), fixture.Resource); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("malformed registration control = %v, want evidence fault", err)
	}
	t.Run("operation proof", func(t *testing.T) {
		fault := pathproof.Result(operationproof.ID)
		fixture.Store.SetFaultInjector(fault)
		t.Cleanup(func() { fixture.Store.SetFaultInjector(nil) })
		result := responseclock.Run(t, func() commandcapture.Result {
			return commandcapture.Of(workspacecommand.Response(t.Context(), fixture.Store, fixture.Resource, operationproof.ID, controlresponse.New("workspace"), workspace.ErrBusy))
		})
		if fault.Barriers.Load() != 1 || errors.Is(result.Err, task.ErrEvidenceFault) || errors.Is(result.Err, taskfault.ErrIdentityMismatch) || errors.Is(result.Err, workspace.ErrBusy) {
			t.Fatalf("response after %d result proof failures = %v, want only the proof failure", fault.Barriers.Load(), result.Err)
		}
		operationproof.RequireWithheld(t, result, id, operationproof.ID)
	})
	t.Run("action", func(t *testing.T) {
		ack := workspaceacknowledgement.RequestedAction(operationproof.ID)
		cause := errors.Join(prooferr.ErrUncertainDurability, os.ErrPermission)
		result := commandcapture.Of(workspacecommand.ActionResponse(t.Context(), fixture.Store, fixture.Resource, "exec", false, ack, controlresponse.New("workspace"), cause))
		if !errors.Is(result.Err, os.ErrPermission) || errors.Is(result.Err, task.ErrEvidenceFault) {
			t.Fatalf("failed action lost its native cause or added a secondary verdict: %v", result.Err)
		}
		operationproof.RequireWithheld(t, result, id, operationproof.ID)
	})
	t.Run("acknowledgement", func(t *testing.T) {
		fault := &proofrefusal.Fault{}
		fixture.Store.SetFaultInjector(fault)
		t.Cleanup(func() { fixture.Store.SetFaultInjector(nil) })
		ack := workspaceacknowledgement.RequestedAction(operationproof.ID)
		result := responseclock.Run(t, func() commandcapture.Result {
			return commandcapture.Of(workspacecommand.ActionResponse(t.Context(), fixture.Store, fixture.Resource, "exec", false, ack, controlresponse.New("workspace"), workspace.ErrBusy))
		})
		if fault.Count() != 1 || errors.Is(result.Err, task.ErrEvidenceFault) || errors.Is(result.Err, workspace.ErrBusy) {
			t.Fatalf("response after %d acknowledgement proofs = %v", fault.Count(), result.Err)
		}
		operationproof.RequireWithheld(t, result, id, operationproof.ID)
	})
}
