package capture

import (
	"strings"
	"testing"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/task"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	wsdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	wsoutcome "github.com/hishamkaram/delegation-layer/internal/workspaces/outcome"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	operationfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operation"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operationfiles"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

// sealedCaptureWithArtifacts commits a capture whose receipt and helper result
// name the same retained artifacts, through the production capture recorder.
func sealedCaptureWithArtifacts(t *testing.T) (*recoveryfixture.RecoveryFixture, string) {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	subject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: fixture.Resource.Request().TaskID, SHA256: fixture.Resource.Request().RequestSHA256}
	reservation, err := fixture.Resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	if err = fixture.Resource.RecordCaptureObligation(t.Context(), reservation, subject); err != nil {
		t.Fatal(err)
	}
	operationID := strings.Repeat("d", 32)
	operation := recoveryfixture.OpenRecoveryOperation(t, fixture, operationID, workspace.OperationCapture, subject)
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	source := recoveryfixture.RecoverySource(fixture)
	if err = fixture.Resource.RecordSource(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	artifacts := []artifactcontract.Artifact{
		operationfiles.WriteOperationArtifact(t, fixture.Store, operationID, capturecontract.CapturePatchName, "patch\n"),
		operationfiles.WriteOperationArtifact(t, fixture.Store, operationID, capturecontract.CaptureNameStatusName, "M\x00file\x00"),
	}
	operationlife.RunRealGuardianLifetime(t, fixture.Store, operation, func() {
		candidate := capturecontract.CaptureCandidate{
			SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID, OperationID: operationID, Subject: subject,
			BaseOID: source.BaseOID, ObservedHEAD: strings.Repeat("e", 40), TreeOID: strings.Repeat("f", 40), ObjectFormat: source.ObjectFormat,
			SnapshotRef: "refs/delegate/capture-" + operationID,
		}
		if recordErr := fixture.Resource.RecordCaptureCandidate(t.Context(), candidate); recordErr != nil {
			t.Fatal(recordErr)
		}
		result := operationfixture.SucceededResult(operation)
		result.Artifacts = artifacts
		if recordErr := operation.RecordResult(t.Context(), result); recordErr != nil {
			t.Fatal(recordErr)
		}
	})
	if _, err = recordWorkspaceCapture(t.Context(), fixture.Resource, operation.Request(), reservation, func() (workspace.OperationResult, guardianclosure.ClosureProof, error) {
		return wsresult.AcceptedOperation(t.Context(), fixture.Store, operation)
	}); err != nil {
		t.Fatal(err)
	}
	return fixture, operationID
}

func TestDescribeOperationShowsCaptureArtifactsOnceInFlatProjection(t *testing.T) {
	fixture, operationID := sealedCaptureWithArtifacts(t)
	description, err := wsdescription.Describe(t.Context(), fixture.Resource)
	if err != nil || description.Capture == nil || len(description.Artifacts) != 2 {
		t.Fatalf("resource description = %+v, %v", description, err)
	}
	if err = wsoutcome.DescribeOperation(t.Context(), fixture.Store, fixture.Resource, operationID, &description); err != nil {
		t.Fatal(err)
	}
	if len(description.Artifacts) != 2 || len(description.Capture.Artifacts) != 2 || description.Operation == nil || len(description.Operation.Artifacts) != 2 {
		t.Fatalf("flat=%d capture=%d operation=%+v; want flat artifacts once and nested lists unchanged", len(description.Artifacts), len(description.Capture.Artifacts), description.Operation)
	}
	for index, artifact := range description.Artifacts {
		if artifact.OperationID != operationID || artifact.Path == "" || artifact.Name != description.Capture.Artifacts[index].Name {
			t.Fatalf("flat artifact %d = %+v", index, artifact)
		}
	}
}
