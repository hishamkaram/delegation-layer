package existingview_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
)

func TestDispatchExistingIDConflictStopsBeforeAdmission(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	briefPath := filepath.Join(t.TempDir(), "changed.md")
	testfile.Write(t, briefPath, []byte("changed brief"))

	var stdout, stderr bytes.Buffer
	code := app.Run([]string{
		"dispatch", "--budget", "1m", "--json", "--root", store.Root, "--id", req.TaskID,
		"--pueue-config", filepath.Join(t.TempDir(), "missing.yml"),
		"--provider", req.Provider, "--brief", briefPath, "--cwd", req.CanonicalCwd,
		"--runner", filepath.Join(t.TempDir(), "runner"),
	}, &stdout, &stderr, app.Dependencies{ResourceChecker: resourcecheck.Clear(), InitialSupervisorExecutable: filepath.Join(t.TempDir(), "missing-pueue")})
	if code != 2 {
		t.Fatalf("conflict exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.TaskRecord != "created" || response.Failure == nil ||
		response.Failure.Code != "task_request_conflict" ||
		response.Failure.Stage != "existing-task" ||
		response.Failure.NextAction != "check_status" {
		t.Fatalf("existing identity conflict was not classified safely: %+v", response)
	}
	if _, err := td.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("conflicting dispatch admitted existing task: %v", err)
	}
}

func TestDispatchValidationFailureKeepsExplicitTaskPresenceUnknown(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)

	var stdout, stderr bytes.Buffer
	code := app.Run([]string{
		"dispatch", "--budget", "1m", "--json", "--root", store.Root, "--id", req.TaskID,
		"--provider", req.Provider, "--brief", filepath.Join(t.TempDir(), "missing.md"),
		"--cwd", req.CanonicalCwd,
	}, &stdout, &stderr, app.Dependencies{ResourceChecker: resourcecheck.Clear()})
	if code != 2 {
		t.Fatalf("invalid dispatch exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.TaskID != req.TaskID || response.TaskRecord != "unknown" || response.Failure == nil ||
		response.Failure.Code != "invalid_request" ||
		response.Failure.Stage != "validate-request" ||
		response.Failure.NextAction != "stop_and_report" {
		var failure failureview.Failure
		if response.Failure != nil {
			failure = *response.Failure
		}
		t.Fatalf("validation failure misreported an explicit task ID: task_id=%q task_record=%q failure=%+v",
			response.TaskID, response.TaskRecord, failure)
	}
}

func TestDispatchGeneratedIDValidationFailureRemainsCorrectable(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	cwd := t.TempDir()
	brief := filepath.Join(t.TempDir(), "brief.md")
	testfile.Write(t, brief, []byte("dispatch brief"))
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{
		"dispatch", "--json", "--root", root, "--provider", "antigravity:print",
		"--brief", brief, "--cwd", cwd, "--budget", "2m", "--native-timeout", "5m",
	}, &stdout, &stderr, app.Dependencies{ResourceChecker: resourcecheck.Clear()})
	if code != 2 {
		t.Fatalf("invalid generated-ID dispatch exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.TaskID == "" || response.TaskRecord != "not_created" || response.Failure == nil ||
		response.Failure.Code != "invalid_request" ||
		response.Failure.Stage != "validate-request" ||
		response.Failure.NextAction != "correct_request" {
		var failure failureview.Failure
		if response.Failure != nil {
			failure = *response.Failure
		}
		t.Fatalf("generated task ID validation failure was not safely correctable: task_id=%q task_record=%q failure=%+v",
			response.TaskID, response.TaskRecord, failure)
	}
}
