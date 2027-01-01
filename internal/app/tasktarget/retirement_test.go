package tasktarget_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pressure"

	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/retirementtest"
)

// retireAppTask retires a natively closed, unpublished task through the
// production store and returns its root and ID.
func retireAppTask(t *testing.T) (*taskdir.Store, string) {
	t.Helper()
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	retirementtest.Retire(t, store, td)
	return store, td.TaskID
}

func runRetirementJSON(t *testing.T, args []string) (int, controlresponse.Envelope) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	// The load of the host that runs the test must not refuse a dispatch first.
	idle := pressure.New(t, pressure.Script{})
	code := app.Run(args, &stdout, &stderr, app.Dependencies{ResourceChecker: idle})
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("%s did not emit JSON: exit=%d stdout=%q stderr=%q: %v", args[0], code, &stdout, &stderr, err)
	}
	return code, response
}

func requireTaskPrunedFact(t *testing.T, command string, code int, response controlresponse.Envelope, id string) {
	t.Helper()
	fact := response.ControlFact
	if code != 1 || fact == nil || fact.ReasonCode != "task_pruned" || fact.NextAction != "none" || fact.ResourceID != id {
		t.Fatalf("%s of retired task: exit=%d response=%+v fact=%+v", command, code, response, fact)
	}
}

func TestStatusReportsRetiredTaskWithArchivalSynopsisOnly(t *testing.T) {
	store, id := retireAppTask(t)
	code, response := runRetirementJSON(t, []string{"status", id, "--root", store.Root, "--json"})
	requireTaskPrunedFact(t, "status", code, response, id)
	retirement := response.Retirement
	if response.History != "pruned" || retirement == nil || retirement.Publication != string(taskretirement.TaskRetirementUnpublished) || retirement.ClosureKind == "" || retirement.ClosedAt == "" || retirement.RetiredAt == "" {
		t.Fatalf("status synopsis = history %q retirement %+v", response.History, retirement)
	}
	if response.Outcome != nil || response.Liveness != task.LivenessUndetermined.String() || response.Publication != task.PublicationUnknown.String() {
		t.Fatalf("status reconstructed a retired task's outcome or liveness: %+v", response)
	}
}

func TestRetiredTaskCommandsReportTaskPruned(t *testing.T) {
	store, id := retireAppTask(t)
	for _, args := range [][]string{
		{"collect", id, "--root", store.Root, "--json"},
		{"logs", id, "--root", store.Root, "--json"},
		{"cancel", id, "--root", store.Root, "--json"},
	} {
		code, response := runRetirementJSON(t, args)
		requireTaskPrunedFact(t, args[0], code, response, id)
		if response.History != "" || response.Outcome != nil {
			t.Fatalf("%s projected history or an outcome for a retired task: %+v", args[0], response)
		}
	}
	code, response := runRetirementJSON(t, []string{"wait", "--root", store.Root, "--watch", "0s", "--json", id})
	failure := response.Failure
	if code != 1 || failure == nil || failure.Code != "task_pruned" || failure.NextAction != "none" || response.ControlFact == nil || response.ControlFact.ReasonCode != "task_pruned" || response.Wait != nil {
		// A retired task can never become ready; no summary may read as pending.
		t.Fatalf("wait of retired task: exit=%d response=%+v failure=%+v", code, response, failure)
	}
}

func TestCommandsKeepTaskNotFoundWithoutRetirementRecord(t *testing.T) {
	store, _ := retireAppTask(t)
	never := strings.Repeat("e", 32)
	code, response := runRetirementJSON(t, []string{"status", never, "--root", store.Root, "--json"})
	if code != 1 || response.ControlFact == nil || response.ControlFact.ReasonCode != "task_not_found" || response.History != "" || response.Retirement != nil {
		t.Fatalf("status of never-created task: exit=%d response=%+v", code, response)
	}
	code, response = runRetirementJSON(t, []string{"wait", "--root", store.Root, "--watch", "0s", "--json", never})
	if code != 1 || response.Failure == nil || response.Failure.Code != "task_not_found" || response.Wait != nil {
		t.Fatalf("wait of never-created task: exit=%d response=%+v", code, response)
	}
	code, response = runRetirementJSON(t, []string{"collect", never, "--root", store.Root, "--json"})
	if code != 1 || response.ControlFact == nil || response.ControlFact.ReasonCode != "task_not_found" {
		t.Fatalf("collect of never-created task: exit=%d response=%+v", code, response)
	}
}

// An absent task whose retirement record is unreadable cannot be attributed:
// it is neither pruned nor a mistyped ID, so the record fault is reported.
func TestCommandsReportUnreadableRetirementRecordAsEvidenceFault(t *testing.T) {
	store, id := retireAppTask(t)
	retirementtest.CorruptRecord(t, store, id)
	for _, command := range []string{"status", "collect"} {
		code, response := runRetirementJSON(t, []string{command, id, "--root", store.Root, "--json"})
		if code == 0 || response.ControlFact != nil && (response.ControlFact.ReasonCode == "task_not_found" || response.ControlFact.ReasonCode == "task_pruned") || response.History != "" {
			t.Fatalf("%s with unreadable retirement record: exit=%d response=%+v fact=%+v", command, code, response, response.ControlFact)
		}
		if !strings.Contains(response.Error, "retirement record") {
			t.Fatalf("%s error %q does not report the retirement-record fault", command, response.Error)
		}
	}
}

// A writer such as cancel's stop preparation classifies a retirement under
// its own exclusion. The app projects that pure ErrTaskPruned as task_pruned;
// an independent fault joined to it keeps the fault.
func TestTaskTargetProjectsWriterClassifiedRetirement(t *testing.T) {
	store, id := retireAppTask(t)
	writerErr := fmt.Errorf("%w: task %s", taskretirement.ErrTaskPruned, id)
	var fact *controlfact.ControlFactError
	if err := tasktarget.Classify(t.Context(), store, id, writerErr); !errors.As(err, &fact) || fact.ReasonCode != "task_pruned" || fact.NextAction != "none" {
		t.Fatalf("writer-classified retirement = %v, want the task_pruned fact", err)
	}
	joined := errors.Join(writerErr, errors.New("injected stop-record fault"))
	if err := tasktarget.Classify(t.Context(), store, id, joined); errors.As(err, &fact) {
		t.Fatalf("retirement joined to an independent fault = %v, want the fault kept", err)
	}
}

func TestRetiredTaskInteractionRecoveryAndResultCommandsReportTaskPruned(t *testing.T) {
	store, id := retireAppTask(t)
	inputs := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(inputs, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	answers := write("answers.json", "{}")
	steering := write("steer.md", "steer")
	descriptor := write("descriptor.json", `{"basename":"result.txt","length":1,"sha256":"`+taskdigest.ComputeSHA256([]byte("x"))+`"}`)
	message := strings.Repeat("d", 32)
	for _, args := range [][]string{
		{"events", id, "--root", store.Root, "--json"},
		{"reply", id, "--request", "request-1", "--answers", answers, "--id", message, "--root", store.Root, "--json"},
		{"steer", id, "--id", message, "--brief", steering, "--root", store.Root, "--json"},
		{"recheck", id, "--root", store.Root, "--json"},
		{"settle", id, "--prepare", "--root", store.Root, "--json"},
		{"result", "read", id, "--expected-descriptor", descriptor, "--root", store.Root, "--json"},
		{"result", "save", id, "--expected-descriptor", descriptor, "--output", filepath.Join(inputs, "saved.txt"), "--root", store.Root, "--json"},
	} {
		t.Run(strings.Join(args[:2], " "), func(t *testing.T) {
			code, response := runRetirementJSON(t, args)
			requireTaskPrunedFact(t, args[0], code, response, id)
			if response.Outcome != nil || response.Saved != nil || response.ResultRange != nil {
				t.Fatalf("%s projected data for a retired task: %+v", args[0], response)
			}
		})
	}
	if _, err := os.Lstat(filepath.Join(inputs, "saved.txt")); !os.IsNotExist(err) {
		t.Fatalf("result save wrote an output for a retired task: %v", err)
	}
}
