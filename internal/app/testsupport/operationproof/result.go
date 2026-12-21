package operationproof

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacepublication"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

const ID = "7d7d7d7d7d7d7d7d7d7d7d7d7d7d7d7d"

// Closed leaves a closed verification of the idle
// fixture workspace whose committed result succeeded with its stdout and
// stderr artifacts.
func Closed(t *testing.T, fixture *recoveryfixture.RecoveryFixture) {
	t.Helper()
	subject := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: ID, SHA256: taskdigest.ComputeSHA256([]byte("verification " + ID))}
	request := recoveryfixture.RecoveryOperationRequest(t, fixture, ID, workspace.OperationVerify, subject)
	request.Arguments = []string{"/usr/bin/true"}
	operation := recoveryfixture.OpenSelectionOperation(t, fixture, request)
	artifacts := make([]artifactcontract.Artifact, 0, 2)
	for _, stream := range []string{"stdout", "stderr"} {
		data := []byte(stream + " of the verification\n")
		path := filepath.Join(workspaceoperation.ScratchPath(fixture.Store.Root, ID), stream)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		artifacts = append(artifacts, artifactcontract.Artifact{Name: stream, Length: int64(len(data)), SHA256: taskdigest.ComputeSHA256(data)})
	}
	exit := 0
	result := workspace.OperationResult{
		SchemaVersion: task.SchemaVersion, OperationID: ID, RequestSHA256: operation.Digest(), Status: "succeeded", CommandExit: &exit,
		Artifacts: artifacts,
	}
	if err := workspacepublication.Result(t.Context(), fixture.Store, operation, result); err != nil {
		t.Fatal(err)
	}
	operationlife.SeedRealOperationClosure(t, fixture.Store, operation, workspaceclosure.OperationClosed)
}

// RequireWithheld holds a failed response to the requested
// operation ID with none of the disputed operation's result or derived fields.
func RequireWithheld(t *testing.T, result commandcapture.Result, workspaceID, operationID string) {
	t.Helper()
	code, err, view := result.Code, result.Err, result.Response.Workspace
	if code != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("status after a failed result proof = exit %d, %v; want exit 1 with uncertain durability", code, err)
	}
	want := &workspacedescription.Description{ID: workspaceID, OperationID: operationID, Isolation: "git-worktree", State: "undetermined", EvidenceState: "unknown"}
	if !reflect.DeepEqual(view, want) {
		t.Fatalf("unproven workspace = %+v, want only the requested identities and unknown state", view)
	}
	var output bytes.Buffer
	if err := responsejson.WriteResponse(&output, "workspace", &result.Response, result.Err); err != nil {
		t.Fatal(err)
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.ControlFact != nil || !reflect.DeepEqual(response.Workspace, want) ||
		!strings.Contains(response.Error, "workspace status") || strings.Contains(response.Error, "inspect_evidence") {
		t.Fatalf("disputed response on the wire: control=%+v workspace=%+v", response.ControlFact, response.Workspace)
	}
}
