package recheckcommand_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recoveryfixture"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrecheck "github.com/hishamkaram/delegation-layer/internal/task/recheck"
)

func TestRecheckCommandIsOfflineAndRetainsRejectedPublication(t *testing.T) {
	target := predicateref.PredicateRef{Adapter: "codex:exec", Mode: "read-only", Version: "app-recovery-v1", SHA256: taskdigest.ComputeSHA256([]byte("app-recovery-v1"))}
	recovery := recoveryfixture.New(target, "offline answer", nil)
	diagnostic := outputdiagnostic.OutputDiagnostic{Code: "incomplete_output", Message: "provider output did not contain a complete answer", Field: "result"}
	sourceInterpreter := recoveryfixture.New(predicateref.FixturePredicateRef(), "", []outputdiagnostic.OutputDiagnostic{diagnostic})
	registry, err := predicate.New(sourceInterpreter, recovery)
	if err != nil {
		t.Fatal(err)
	}
	root, taskID := recoveryfixture.Rejected(t, registry)

	assertRecoveryOffered(t, registry, root, taskID, diagnostic)

	response := runRecheckTestCommand(t, registry, root, taskID, "recheck", 0)
	assertRecoveredResponse(t, response, target, "offline answer")
	if recovery.Calls() != 1 {
		t.Fatalf("unexpected recovery calls=%d", recovery.Calls())
	}
	runRecheckTestCommand(t, registry, root, taskID, "recheck", 0)
	if recovery.Calls() != 1 {
		t.Fatalf("cached recheck invoked interpreter: %d", recovery.Calls())
	}
	finalCollect := runRecheckTestCommand(t, registry, root, taskID, "collect", 4)
	if finalCollect.Failure == nil || finalCollect.Failure.NextAction != "stop_and_report" {
		t.Fatalf("assessed rejected collect still advertised recheck: %+v", finalCollect)
	}
}

func assertRecoveredResponse(t *testing.T, response controlresponse.Envelope, target predicateref.PredicateRef, wantAnswer string) {
	t.Helper()
	if response.Publication != task.PublicationRejected.String() || response.Outcome == nil || response.Recheck == nil || response.Recheck.Status != taskrecheck.RecheckStatusRecovered {
		t.Fatalf("original rejection or recovery missing: %+v", response)
	}
	if response.Recheck.Answer == nil || !filepath.IsAbs(response.Recheck.AnswerPath) || !filepath.IsAbs(response.Recheck.ReportPath) || response.Recheck.Target != target {
		t.Fatalf("recovery answer/target missing: %+v", response.Recheck)
	}
	if response.Error != "" || response.Failure != nil {
		t.Fatalf("recovered response retained original error: %+v", response)
	}
	answer, err := os.ReadFile(response.Recheck.AnswerPath)
	if err != nil || string(answer) != wantAnswer {
		t.Fatalf("public answer path unreadable: %q %v", answer, err)
	}
}

func assertRecoveryOffered(t *testing.T, registry predicate.Registry, root, taskID string, diagnostic outputdiagnostic.OutputDiagnostic) {
	t.Helper()
	collectResponse := runRecheckTestCommand(t, registry, root, taskID, "collect", 4)
	if collectResponse.Publication != task.PublicationRejected.String() || collectResponse.Failure == nil || collectResponse.Failure.NextAction != "recheck" {
		t.Fatalf("eligible rejected collect did not advertise recheck: %+v", collectResponse)
	}
	if len(collectResponse.Diagnostics) != 1 || collectResponse.Diagnostics[0] != diagnostic || collectResponse.Error != diagnostic.Code+": "+diagnostic.Message {
		t.Fatalf("rejection diagnostic was not exposed safely: %+v", collectResponse)
	}
	statusResponse := runRecheckTestCommand(t, registry, root, taskID, "status", 0)
	if len(statusResponse.Diagnostics) != 1 || statusResponse.Error != diagnostic.Code+": "+diagnostic.Message {
		t.Fatalf("status omitted rejection diagnostic: %+v", statusResponse)
	}
}

func runRecheckTestCommand(t *testing.T, registry predicate.Registry, root, taskID, command string, wantCode int) controlresponse.Envelope {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"--root", root, command, taskID, "--json"}, &stdout, &stderr, app.Dependencies{PredicateRegistry: func() predicate.Registry { return registry }})
	if code != wantCode || stderr.Len() != 0 {
		t.Fatalf("%s code=%d stdout=%q stderr=%q", command, code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response
}
