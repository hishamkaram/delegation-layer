package workspacecommand_test

import (
	"strings"
	"testing"
	"time"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/operationrelease"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/responseclock"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacecommand"

	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspaceacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	checkpointfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/ownerrelease"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

// acknowledgedVerificationID names the unexpired verification helper of an
// acknowledged action.
var acknowledgedVerificationID = strings.Repeat("7", 32)

// newAcknowledgedVerification reserves the workspace for one unexpired
// verification helper that has not published lifetime intent.
func newAcknowledgedVerification(t *testing.T) (*taskdir.Store, *workspaceresource.Resource, workspaceacknowledgement.ActionAcknowledgement) {
	t.Helper()
	store, resource := resourcefixture.NewResource(t)
	reserveVerification(t, store, resource)
	return store, resource, acknowledgeVerification(t, store, resource)
}

func reserveVerification(t *testing.T, store *taskdir.Store, resource *workspaceresource.Resource) *workspaceoperation.Operation {
	t.Helper()
	subject := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: acknowledgedVerificationID, SHA256: taskdigest.ComputeSHA256([]byte("verification"))}
	request := checkpointfixture.CheckpointOperationRequest(store, acknowledgedVerificationID, workspace.OperationVerify, resource.Request().WorkspaceID, subject, nil, time.Now().Add(time.Hour))
	request.Arguments = []string{"/usr/bin/true"}
	operation := checkpointfixture.OpenCheckpointOperation(t, store, request)
	if _, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectOperation, ID: acknowledgedVerificationID, SHA256: operation.Digest()}); err != nil {
		t.Fatal(err)
	}
	return operation
}

func acknowledgeVerification(t *testing.T, store *taskdir.Store, resource *workspaceresource.Resource) workspaceacknowledgement.ActionAcknowledgement {
	t.Helper()
	ack, err := workspaceacknowledgement.AcknowledgeAction(t.Context(), store, resource, "exec", false, acknowledgedVerificationID)
	if err != nil || !ack.Authorized() {
		t.Fatalf("verification acknowledgement = %+v, %v", ack, err)
	}
	return ack
}

// persistAcknowledgedVerification reserves the verification helper in a
// parent fixture and closes its handle; the child acknowledges it.
func persistAcknowledgedVerification(t *testing.T, fixture *recoveryfixture.RecoveryFixture) {
	t.Helper()
	if err := reserveVerification(t, fixture.Store, fixture.Resource).Close(); err != nil {
		t.Fatal(err)
	}
}

// operationProjection projects the acknowledged operation through path.
func operationProjection(t *testing.T, store *taskdir.Store, resource *workspaceresource.Resource, ack workspaceacknowledgement.ActionAcknowledgement, path string) commandcapture.Result {
	t.Helper()
	if path == "status" {
		return responseclock.Run(t, func() commandcapture.Result {
			return commandcapture.Of(workspacecommand.Response(t.Context(), store, resource, ack.OperationID(), controlresponse.New("workspace"), workspace.ErrPending))
		})
	}
	return responseclock.Run(t, func() commandcapture.Result {
		return commandcapture.Of(workspacecommand.ActionResponse(t.Context(), store, resource, path, false, ack, controlresponse.New("workspace"), workspace.ErrPending))
	})
}

// TestWorkspaceOperationResponsesKeepOwnerFaultJoinedWithPending enters the
// status and acknowledged-action projections with a real recovery error.
func TestWorkspaceOperationResponsesKeepOwnerFaultJoinedWithPending(t *testing.T) {
	for _, path := range []string{"status", "exec"} {
		t.Run(path, func(t *testing.T) {
			fixture := ownerrelease.OwnerReleaseRecoveryFixture(t, persistAcknowledgedVerification, acknowledgedVerificationID)
			if fixture == nil {
				return
			}
			ack := acknowledgeVerification(t, fixture.Store, fixture.Resource)
			fault := operationrelease.Inject(t, fixture.Store, ack.OperationID())
			operationrelease.RequireResponse(t, operationProjection(t, fixture.Store, fixture.Resource, ack, path), ack.OperationID(), fault)
		})
	}
}

func TestWorkspaceOperationResponsesPendingOnly(t *testing.T) {
	for _, path := range []string{"status", "exec"} {
		store, resource, ack := newAcknowledgedVerification(t)
		operationrelease.RequireResponse(t, operationProjection(t, store, resource, ack, path), ack.OperationID(), nil)
	}
}
