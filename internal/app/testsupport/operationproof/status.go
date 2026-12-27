package operationproof

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/forgetfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pathproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/responseclock"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacecommand"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacewatch"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspaceacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/proofrefusal"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/verificationfixture"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

// The workspace request itself is an acting read. If that proof failed
// even a clean close must leave only the requested IDs in the response.
func UncertainLoadPreservesRequestedIDs(t *testing.T, parse func([]string) (commandinput.Values, error)) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	id := fixture.Resource.Request().WorkspaceID
	args, err := parse([]string{"workspace", "status", id, "--operation", ID})
	if err != nil {
		t.Fatal(err)
	}
	fault := &pathproof.Fault{Scope: filepath.Join("workspaces", id), Callers: []string{"/internal/workspace/resource.loadResource"}}
	fixture.Store.SetFaultInjector(fault)
	resource, err := workspaceresource.LoadResource(t.Context(), fixture.Store, args.WorkspaceID)
	fixture.Store.SetFaultInjector(nil)
	if resource != nil {
		t.Fatalf("unproven resource returned: load=%v close=%v", err, resource.Close())
	}
	if fault.Barriers.Load() != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("after %d workspace request barriers: %v", fault.Barriers.Load(), err)
	}
	result := commandcapture.Of(commandfailure.Result(controlresponse.New("workspace"), err, 1))
	result = commandcapture.Of(workspacecommand.AfterClose(result.Response, result.Code, result.Err, args, nil))
	RequireWithheld(t, result, id, ID)
}

// When the requested operation's result proof fails, status reports the
// failure without projecting the success its unproven records show. The
// withheld projection is no fallback read: the response reaches no barrier,
// even when every barrier would fail.
func StatusWithholdsOperationWhoseResultProofFailed(t *testing.T, defaults func() workspacesubmission.OperationOptions) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	Closed(t, fixture)
	proofFault := pathproof.Result(ID)
	fixture.Store.SetFaultInjector(proofFault)
	t.Cleanup(func() { fixture.Store.SetFaultInjector(nil) })
	arguments := commandinput.Values{WorkspaceOptions: commandinput.WorkspaceOptions{WorkspaceAction: "status", WorkspaceID: fixture.Resource.Request().WorkspaceID, WorkspaceOperationID: ID}}
	actionErr := responseclock.Run(t, func() error {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		return workspacewatch.Watch(ctx, fixture.Store, fixture.Resource, defaults(), arguments.WorkspaceOperationID, arguments.Watch)
	})
	if proofFault.Barriers.Load() != 1 || !errors.Is(actionErr, prooferr.ErrUncertainDurability) {
		t.Fatalf("status observation = %v after %d operation barriers; want the failed result proof", actionErr, proofFault.Barriers.Load())
	}
	responseFault := &proofrefusal.Fault{}
	fixture.Store.SetFaultInjector(responseFault)
	result := commandcapture.Of(workspacecommand.ActionResponse(t.Context(), fixture.Store, fixture.Resource, "status", false, workspaceacknowledgement.RequestedAction(ID), controlresponse.New("workspace"), actionErr))
	fixture.Store.SetFaultInjector(nil)
	if responseFault.Count() != 0 {
		t.Fatalf("response after a failed proof reached %d barriers; want none", responseFault.Count())
	}
	RequireWithheld(t, result, arguments.WorkspaceID, arguments.WorkspaceOperationID)
}

// A busy or pending action is provisional. When the response's own acting
// acknowledgement or description then fails its proof, only that failure is
// reported; a healthy busy forget whose intent is committed stays pending.
func BusyIsWithheldBesideUncertainResponse(t *testing.T, run func(commandinput.Values) commandcapture.Result) {
	t.Run("acknowledgement", func(t *testing.T) {
		fixture := forgetfixture.New(t, nil)
		fault := &proofrefusal.Fault{}
		fixture.Store.SetFaultInjector(fault)
		t.Cleanup(func() { fixture.Store.SetFaultInjector(nil) })
		result := responseclock.Run(t, func() commandcapture.Result {
			return commandcapture.Of(workspacecommand.ActionResponse(t.Context(), fixture.Store, fixture.Resource, "forget", false, workspaceacknowledgement.RequestedAction(""), controlresponse.New("workspace"), workspace.ErrBusy))
		})
		fixture.Store.SetFaultInjector(nil)
		requireBusyWithheld(t, result, fault)
	})
	t.Run("description", func(t *testing.T) {
		fixture := recoveryfixture.NewRecoveryFixture(t)
		operationID := strings.Repeat("e", 32)
		verificationfixture.Expire(t, fixture, operationID)
		fault := &proofrefusal.Fault{}
		fixture.Store.SetFaultInjector(fault)
		t.Cleanup(func() { fixture.Store.SetFaultInjector(nil) })
		result := responseclock.Run(t, func() commandcapture.Result {
			return commandcapture.Of(workspacecommand.ActionResponse(t.Context(), fixture.Store, fixture.Resource, "status", false, workspaceacknowledgement.RequestedAction(operationID), controlresponse.New("workspace"), workspace.ErrBusy))
		})
		fixture.Store.SetFaultInjector(nil)
		requireBusyWithheld(t, result, fault)
	})
	t.Run("healthy busy forget", func(t *testing.T) {
		fixture := forgetfixture.New(t, nil)
		owner, err := fixture.Resource.AcquireUseOwner(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if releaseErr := owner.Release(); releaseErr != nil {
				t.Error(releaseErr)
			}
		})
		result := run(commandinput.Values{Root: fixture.Store.Root, WorkspaceOptions: commandinput.WorkspaceOptions{WorkspaceAction: "forget", WorkspaceID: fixture.Resource.Request().WorkspaceID}})
		if result.Code != 3 || result.Err != nil || result.Response.Workspace == nil || result.Response.Workspace.NextAction != "watch_workspace" {
			t.Fatalf("healthy busy forget = exit %d %+v, %v; want exit 3 watching the workspace", result.Code, result.Response.Workspace, result.Err)
		}
	})
}

func requireBusyWithheld(t *testing.T, result commandcapture.Result, fault *proofrefusal.Fault) {
	t.Helper()
	if fault.Count() == 0 {
		t.Fatal("the response reached no barrier; the fixture does not exercise a failed proof")
	}
	causeassert.Reject(t, "failed proof", result.Err, workspace.ErrBusy)
	if result.Code != 1 || !errors.Is(result.Err, prooferr.ErrUncertainDurability) {
		t.Fatalf("response after a failed proof = exit %d, %v; want exit 1 with uncertain durability and no busy verdict", result.Code, result.Err)
	}
}
