package operation

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
)

func TestOperationResultValidationRejectsMalformedVerdicts(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*contract.OperationResult)
	}{
		{name: "successful result has a reason", mutate: func(result *contract.OperationResult) { result.ReasonCode = "unexpected" }},
		{name: "failed result has no reason", mutate: func(result *contract.OperationResult) { result.Status = "failed" }},
		{name: "failed result has unsafe reason", mutate: func(result *contract.OperationResult) { result.Status, result.ReasonCode = "failed", "worker failed" }},
		{name: "capture has unknown artifact", mutate: func(result *contract.OperationResult) { result.Artifacts[0].Name = "diagnostic.log" }},
		{name: "capture has duplicate artifact", mutate: func(result *contract.OperationResult) { result.Artifacts[1].Name = result.Artifacts[0].Name }},
		{name: "capture artifact is truncated", mutate: func(result *contract.OperationResult) { result.Artifacts[0].Truncated = true }},
		{name: "successful capture is missing an artifact", mutate: func(result *contract.OperationResult) { result.Artifacts = result.Artifacts[:1] }},
		{name: "capture has half of the turn pair", mutate: func(result *contract.OperationResult) {
			result.Artifacts = append(result.Artifacts, artifactcontract.Artifact{Name: "turn-diff.patch", Omitted: "limit"})
		}},
		{name: "capture has turn files without cumulative files", mutate: func(result *contract.OperationResult) {
			result.Artifacts = []artifactcontract.Artifact{{Name: "turn-diff.patch", Omitted: "limit"}, {Name: "turn-name-status.z", Omitted: "limit"}}
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			operation := newOperationValidationFixture(t, contract.OperationCapture)
			valid := operationValidationCaptureResult(operation)
			result := valid
			result.Artifacts = append([]artifactcontract.Artifact(nil), valid.Artifacts...)
			testCase.mutate(&result)
			if err := operation.RecordResult(t.Context(), result); !errors.Is(err, taskfault.ErrIdentityMismatch) {
				t.Fatalf("RecordResult error=%v, want identity mismatch", err)
			}
		})
	}

	operation := newOperationValidationFixture(t, contract.OperationCapture)
	valid := operationValidationCaptureResult(operation)
	if err := operation.RecordResult(t.Context(), valid); err != nil {
		t.Fatalf("valid RecordResult failed: %v", err)
	}
	got, err := operation.Result(t.Context())
	if err != nil {
		t.Fatalf("valid Result failed: %v", err)
	}
	if !reflect.DeepEqual(got, valid) {
		t.Fatalf("stored result=%+v, want %+v", got, valid)
	}
}

func TestOperationResultValidationKeepsFiniteFailureDiagnostics(t *testing.T) {
	operation := newOperationValidationFixture(t, contract.OperationVerify)
	result := operationValidationVerifyResult(operation)
	result.Status = "failed"
	result.ReasonCode = "future_workspace_failure"
	result.CommandExit = nil
	if err := operation.RecordResult(t.Context(), result); err != nil {
		t.Fatalf("failed result with finite diagnostics was rejected: %v", err)
	}
	got, err := operation.Result(t.Context())
	if err != nil {
		t.Fatalf("failed Result failed: %v", err)
	}
	if !reflect.DeepEqual(got, result) {
		t.Fatalf("stored failure=%+v, want %+v", got, result)
	}
}

func TestOperationResultValidationRejectsMalformedVerifyArtifacts(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*contract.OperationResult)
	}{
		{name: "verify has unknown artifact", mutate: func(result *contract.OperationResult) { result.Artifacts[0].Name = "diff.patch" }},
		{name: "verify has duplicate artifact", mutate: func(result *contract.OperationResult) { result.Artifacts[1].Name = result.Artifacts[0].Name }},
		{name: "verify omits artifact", mutate: func(result *contract.OperationResult) {
			result.Artifacts[0].Omitted = "limit"
			result.Artifacts[0].Length, result.Artifacts[0].SHA256, result.Artifacts[0].Truncated = 0, "", false
		}},
		{name: "verify truncation has short length", mutate: func(result *contract.OperationResult) {
			result.Artifacts[0].Length = artifactcontract.ArtifactLimit - 1
		}},
		{name: "successful verify is missing an artifact", mutate: func(result *contract.OperationResult) { result.Artifacts = result.Artifacts[:1] }},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			operation := newOperationValidationFixture(t, contract.OperationVerify)
			result := operationValidationVerifyResult(operation)
			testCase.mutate(&result)
			if err := operation.RecordResult(t.Context(), result); !errors.Is(err, taskfault.ErrIdentityMismatch) {
				t.Fatalf("RecordResult error=%v, want identity mismatch", err)
			}
		})
	}
}

func TestOperationResultValidationAcceptsProducerShapes(t *testing.T) {
	cases := []struct {
		name string
		kind string
		make func(*Operation) contract.OperationResult
	}{
		{name: "capture allows omitted overflow", kind: contract.OperationCapture, make: operationValidationCaptureResultWithOmission},
		{name: "capture allows the complete turn pair", kind: contract.OperationCapture, make: func(operation *Operation) contract.OperationResult {
			result := operationValidationCaptureResult(operation)
			result.Artifacts = append(result.Artifacts, artifactcontract.Artifact{Name: "turn-diff.patch", Length: 0, SHA256: journaltest.SHA('4')}, artifactcontract.Artifact{Name: "turn-name-status.z", Omitted: "limit"})
			return result
		}},
		{name: "verify allows nonzero command and truncation", kind: contract.OperationVerify, make: operationValidationVerifyResult},
		{name: "lifecycle operation has no artifacts", kind: contract.OperationProvision, make: operationValidationProvisionResult},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			operation := newOperationValidationFixture(t, testCase.kind)
			result := testCase.make(operation)
			if err := operation.RecordResult(t.Context(), result); err != nil {
				t.Fatalf("RecordResult failed: %v", err)
			}
			if _, err := operation.Result(t.Context()); err != nil {
				t.Fatalf("Result failed: %v", err)
			}
		})
	}
}

func TestOperationResultValidationRejectsMalformedStoredResult(t *testing.T) {
	operation := newOperationValidationFixture(t, contract.OperationVerify)
	result := operationValidationVerifyResult(operation)
	result.ReasonCode = "unexpected"
	if _, err := operation.control.PutContext(t.Context(), "result.json", result); err != nil {
		t.Fatalf("seed malformed result: %v", err)
	}
	if _, err := operation.Result(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("Result error=%v, want identity mismatch", err)
	}
}

// A stored success that fails validation is no result: Result returns no
// candidate, so no caller can project the rejected success beside its error.
func TestOperationResultReturnsNoCandidateWhenValidationFails(t *testing.T) {
	operation := newOperationValidationFixture(t, contract.OperationVerify)
	result := operationValidationVerifyResult(operation)
	result.RequestSHA256 = journaltest.SHA('9')
	if _, err := operation.control.PutContext(t.Context(), "result.json", result); err != nil {
		t.Fatalf("seed result for another request: %v", err)
	}
	got, err := operation.Result(t.Context())
	if !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("Result error=%v, want identity mismatch", err)
	}
	if got.OperationID != "" || got.Status != "" {
		t.Fatalf("Result candidate=%+v, want none beside its validation error", got)
	}
}

func newOperationValidationFixture(t *testing.T, kind string) *Operation {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	digest := journaltest.SHA('d')
	request := contract.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, OperationID: journaltest.ID('e'), WorkspaceID: journaltest.ID('f'),
		Kind: kind, Subject: journaltest.SubjectFor('a'), Deadline: time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano),
		WorkerExecutable: "/bin/worker", WorkerSHA256: digest,
		Supervisor: supervisorref.SupervisorRef{
			ClientExecutable: "/fixture/pueue-client", ClientSHA256: journaltest.SHA('b'), ResolvedConfigSHA256: journaltest.SHA('c'),
			Endpoint: "unix:/fixture/pueue.sock", ConfigPath: "/fixture/pueue.conf", ConfigDigest: journaltest.SHA('1'), ObservedVersion: "fixture",
		},
	}
	if kind == contract.OperationVerify {
		request.Arguments = []string{"/bin/true"}
	}
	operation, err := OpenOperation(t.Context(), store, request)
	if err != nil {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := operation.Close(); err != nil {
			t.Error(err)
		}
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return operation
}

func operationValidationBaseResult(operation *Operation, status string) contract.OperationResult {
	request := operation.Request()
	return contract.OperationResult{SchemaVersion: task.SchemaVersion, OperationID: request.OperationID, RequestSHA256: operation.Digest(), Status: status}
}

func operationValidationCaptureResult(operation *Operation) contract.OperationResult {
	result := operationValidationBaseResult(operation, "succeeded")
	result.Artifacts = []artifactcontract.Artifact{
		{Name: "diff.patch", Length: 0, SHA256: journaltest.SHA('2')},
		{Name: "name-status.z", Length: 0, SHA256: journaltest.SHA('3')},
	}
	return result
}

func operationValidationCaptureResultWithOmission(operation *Operation) contract.OperationResult {
	result := operationValidationCaptureResult(operation)
	result.Artifacts[0] = artifactcontract.Artifact{Name: "diff.patch", Omitted: "limit"}
	return result
}

func operationValidationVerifyResult(operation *Operation) contract.OperationResult {
	result := operationValidationBaseResult(operation, "succeeded")
	exitCode := 7
	result.CommandExit = &exitCode
	result.Artifacts = []artifactcontract.Artifact{
		{Name: "stdout", Length: artifactcontract.ArtifactLimit, SHA256: journaltest.SHA('4'), Truncated: true},
		{Name: "stderr", Length: 0, SHA256: journaltest.SHA('5')},
	}
	return result
}

func operationValidationProvisionResult(operation *Operation) contract.OperationResult {
	return operationValidationBaseResult(operation, "succeeded")
}
