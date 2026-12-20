package description

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

// A failed operation's diagnostic gets a path only for bytes verified
// present by length and SHA-256 and outside any committed forget inventory.
func TestRetainedFailureDiagnosticNeedsVerifiedUninventoriedBytes(t *testing.T) {
	const operationID = "5c5c5c5c5c5c5c5c5c5c5c5c5c5c5c5c"
	data := []byte("git ref is unreadable\n")
	diagnostic := artifactcontract.Artifact{Name: workspace.FailureDiagnosticName, Length: int64(len(data)), SHA256: taskdigest.ComputeSHA256(data)}
	listed := forgetcontract.ForgetArtifact{OperationID: operationID, Name: diagnostic.Name, Length: diagnostic.Length, SHA256: diagnostic.SHA256}
	other := forgetcontract.ForgetArtifact{OperationID: strings.Repeat("6", 32), Name: diagnostic.Name, Length: diagnostic.Length, SHA256: diagnostic.SHA256}
	failure := wsresult.NewOperationError(operationID, wsresult.RefHiddenReason)
	tests := map[string]struct {
		bytes                     []byte
		artifact                  artifactcontract.Artifact
		status                    string
		err                       error
		intent                    []forgetcontract.ForgetArtifact
		withIntent, corruptIntent bool
		retained                  bool
	}{
		"present without intent":    {bytes: data, artifact: diagnostic, status: "failed", err: failure, retained: true},
		"present outside inventory": {bytes: data, artifact: diagnostic, status: "failed", err: failure, withIntent: true, intent: []forgetcontract.ForgetArtifact{other}, retained: true},
		"present but inventoried":   {bytes: data, artifact: diagnostic, status: "failed", err: failure, withIntent: true, intent: []forgetcontract.ForgetArtifact{listed}},
		"missing":                   {artifact: diagnostic, status: "failed", err: failure},
		"corrupt":                   {bytes: []byte(strings.Repeat("x", len(data))), artifact: diagnostic, status: "failed", err: failure},
		"omitted":                   {bytes: data, artifact: artifactcontract.Artifact{Name: diagnostic.Name, Omitted: "too_large"}, status: "failed", err: failure},
		"unreadable inventory":      {bytes: data, artifact: diagnostic, status: "failed", err: failure, withIntent: true, corruptIntent: true},
		"not a failed verdict":      {bytes: data, artifact: diagnostic, status: "failed", err: errors.New("result unreadable")},
		"succeeded result":          {bytes: data, artifact: diagnostic, status: "succeeded", err: failure},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			fixture := recoveryfixture.NewRecoveryFixture(t)
			path := filepath.Join(workspaceoperation.ScratchPath(fixture.Store.Root, operationID), diagnostic.Name)
			writeDiagnosticBytes(t, path, test.bytes)
			if test.withIntent {
				recordDiagnosticForgetIntent(t, fixture, test.intent)
			}
			if test.corruptIntent {
				fixture.CorruptResourceRecord(t, "forget-intent.json")
			}
			result := workspace.OperationResult{OperationID: operationID, Status: test.status, ReasonCode: wsresult.RefHiddenReason, Artifacts: []artifactcontract.Artifact{test.artifact}}
			got := retainedFailureDiagnostic(t.Context(), fixture.Store, fixture.Resource, operationID, result, test.err)
			requireRetainedDiagnostic(t, got, test.retained, path, diagnostic.SHA256)
		})
	}
}

// writeDiagnosticBytes writes data at path; nil data leaves it absent.
func writeDiagnosticBytes(t *testing.T, path string, data []byte) {
	t.Helper()
	if data == nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func requireRetainedDiagnostic(t *testing.T, got *ArtifactDescription, retained bool, path, digest string) {
	t.Helper()
	if !retained {
		if got != nil {
			t.Fatalf("unretained diagnostic projected %+v", got)
		}
		return
	}
	if got == nil || got.Path != path || got.EvidenceState != "retained" || got.SHA256 != digest {
		t.Fatalf("retained diagnostic = %+v, want retained at %s", got, path)
	}
}

// Deciding the path is a report: the inventory read is passive, so even with
// the acting resource handle it reaches no barrier and cannot fail on one.
func TestRetainedFailureDiagnosticIssuesNoBarrier(t *testing.T) {
	const operationID = "5c5c5c5c5c5c5c5c5c5c5c5c5c5c5c5c"
	data := []byte("git ref is unreadable\n")
	digest := taskdigest.ComputeSHA256(data)
	fixture := recoveryfixture.NewRecoveryFixture(t)
	path := filepath.Join(workspaceoperation.ScratchPath(fixture.Store.Root, operationID), workspace.FailureDiagnosticName)
	writeDiagnosticBytes(t, path, data)
	recordDiagnosticForgetIntent(t, fixture, nil)
	probe := &operationtest.BarrierProbe{}
	operationtest.SetStoreFault(t, fixture.Store, probe)
	result := workspace.OperationResult{
		OperationID: operationID, Status: "failed", ReasonCode: wsresult.RefHiddenReason,
		Artifacts: []artifactcontract.Artifact{{Name: workspace.FailureDiagnosticName, Length: int64(len(data)), SHA256: digest}},
	}
	got := retainedFailureDiagnostic(t.Context(), fixture.Store, fixture.Resource, operationID, result, wsresult.NewOperationError(operationID, wsresult.RefHiddenReason))
	probe.RequireNone(t, "failure diagnostic path decision")
	requireRetainedDiagnostic(t, got, true, path, digest)
}

func recordDiagnosticForgetIntent(t *testing.T, fixture *recoveryfixture.RecoveryFixture, artifacts []forgetcontract.ForgetArtifact) {
	t.Helper()
	releaseID := strings.Repeat("e", 32)
	if err := fixture.Resource.RecordRelease(t.Context(), releasecontract.ReleaseRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID, OperationID: releaseID}); err != nil {
		t.Fatal(err)
	}
	if err := fixture.Resource.RecordRemoved(t.Context(), releaseID); err != nil {
		t.Fatal(err)
	}
	intent := forgetcontract.ForgetIntent{
		SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID, OperationID: strings.Repeat("f", 32),
		Artifacts: artifacts, BudgetNanos: int64(time.Minute), Deadline: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano),
	}
	if err := fixture.Resource.RecordForgetIntent(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
}
