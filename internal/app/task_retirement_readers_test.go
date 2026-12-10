package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/retirementtest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
)

// retireAppTask retires a natively closed, unpublished task through the
// production store and returns its root and ID.
func retireAppTask(t *testing.T) (*taskdir.Store, string) {
	t.Helper()
	store, td, _ := newAppTestTask(t, false)
	retirementtest.Retire(t, store, td)
	return store, td.TaskID
}

func runRetirementJSON(t *testing.T, args []string) (int, Response) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr, Dependencies{})
	var response Response
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("%s did not emit JSON: exit=%d stdout=%q stderr=%q: %v", args[0], code, &stdout, &stderr, err)
	}
	return code, response
}

func requireTaskPrunedFact(t *testing.T, command string, code int, response Response, id string) {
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
	if response.History != "pruned" || retirement == nil || retirement.Publication != string(task.TaskRetirementUnpublished) || retirement.ClosureKind == "" || retirement.ClosedAt == "" || retirement.RetiredAt == "" {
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
	if code != 1 || (response.ControlFact != nil && response.ControlFact.ReasonCode == "task_pruned") {
		t.Fatalf("collect of never-created task became pruned: exit=%d response=%+v", code, response)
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
	writerErr := fmt.Errorf("%w: task %s", task.ErrTaskPruned, id)
	var fact *task.ControlFactError
	if err := prunedTaskError(t.Context(), store, id, writerErr); !errors.As(err, &fact) || fact.ReasonCode != "task_pruned" || fact.NextAction != "none" {
		t.Fatalf("writer-classified retirement = %v, want the task_pruned fact", err)
	}
	joined := errors.Join(writerErr, errors.New("injected stop-record fault"))
	if err := prunedTaskError(t.Context(), store, id, joined); errors.As(err, &fact) {
		t.Fatalf("retirement joined to an independent fault = %v, want the fault kept", err)
	}
}

// settle and recheck act on a task they already opened. A task retired after
// that open is reported as task_pruned, not as a raw missing-file error.
func TestSettleAndRecheckReportTaskRetiredAfterOpen(t *testing.T) {
	store, td, _ := newAppTestTask(t, false)
	retirementtest.CloseLifetime(t, td, task.LifetimeTerminationBudget)
	retirementtest.EnableRetention(t, store)
	retirementtest.RetireClosed(t, store, td.TaskID)
	var fact *task.ControlFactError
	if _, err := settleTaskContext(t.Context(), Arguments{TaskID: td.TaskID}, store, td, Dependencies{}); !errors.As(err, &fact) || fact.ReasonCode != "task_pruned" || fact.NextAction != "none" {
		t.Fatalf("settle of task retired after open = %v, want the task_pruned fact", err)
	}
	result := recheckTask(newResponse("recheck"), store, td, predicate.Default())
	if result.code != 1 || result.response.ControlFact == nil || result.response.ControlFact.ReasonCode != "task_pruned" || result.response.ControlFact.NextAction != "none" {
		t.Fatalf("recheck of task retired after open: exit=%d response=%+v", result.code, result.response)
	}
}

func TestContinueRetiredPredecessorIsPredecessorPruned(t *testing.T) {
	fixture := newRecordedEnvironmentFixture(t, recordedEnvironmentCases()[0])
	store, err := openStore(fixture.root, fixture.deps.storeDependencies(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	td, _ := newAppTaskInStore(t, store, strings.Repeat("b", 32), false, nil)
	retirementtest.Retire(t, store, td)
	code, response := runBriefContinuation(t, fixture, td.TaskID, filepath.Join(fixture.workspace, "missing-override.md"))
	failure := response.Failure
	if code != 1 || response.TaskRecord != "not_created" || failure == nil || failure.Code != "predecessor_pruned" || failure.Stage != "load-predecessor" || failure.NextAction != "correct_request" {
		t.Fatalf("continue of retired predecessor: exit=%d response=%+v failure=%+v", code, response, failure)
	}
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 0)
}

func TestScheduleExecutionReportsRetiredTaskAsPruned(t *testing.T) {
	state, td, _, _ := scheduleExecutionFixture(t, false)
	retirementtest.Retire(t, state, td)
	record, err := state.ReadTaskRetirementContext(t.Context(), td.TaskID)
	if err != nil || record == nil {
		t.Fatalf("retirement record = %+v, %v", record, err)
	}
	response, code, _ := runScheduleTest(t, state.Root, "execution", td.TaskID)
	execution := requireScheduleExecutionRead(t, response, code)
	evidence := execution.LocalEvidence
	if evidence.TaskPresence != "pruned" || evidence.Provenance != "retirement_record" || execution.NextAction != "none" || evidence.Publication != task.PublicationUnknown.String() || evidence.Payload != nil ||
		evidence.Closure != (ScheduleExecutionClosure{Kind: record.ClosureKind, Closed: true}) {
		t.Fatalf("schedule execution of retired task: code=%d execution=%+v evidence=%+v", code, execution, evidence)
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
	descriptor := write("descriptor.json", `{"basename":"result.txt","length":1,"sha256":"`+task.ComputeSHA256([]byte("x"))+`"}`)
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

func TestDispatchRetiredExplicitIDIsTaskPrunedWithoutLaunch(t *testing.T) {
	fixture := newRecordedEnvironmentFixture(t, recordedEnvironmentCases()[0])
	store, err := openStore(fixture.root, fixture.deps.storeDependencies(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	td, _ := newAppTaskInStore(t, store, strings.Repeat("b", 32), false, nil)
	retirementtest.Retire(t, store, td)
	brief := filepath.Join(fixture.workspace, "fresh.md")
	if err = os.WriteFile(brief, []byte("fresh work"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--root", fixture.root, "--pueue-config", fixture.supervisor.Binding().ConfigPath, "dispatch", "--id", td.TaskID, "--provider", fixture.testCase.provider, "--brief", brief, "--cwd", fixture.workspace, "--permission", fixture.testCase.mode, "--budget", "1m0s", "--json"}
	if fixture.testCase.model != "" {
		args = append(args, "--model", fixture.testCase.model)
	}
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr, fixture.deps)
	var response Response
	if err = json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("dispatch exit=%d stdout=%q stderr=%q: %v", code, &stdout, &stderr, err)
	}
	failure := response.Failure
	if code != 1 || response.TaskRecord != "not_created" || failure == nil || failure.Code != "task_pruned" || failure.NextAction != "correct_request" {
		t.Fatalf("dispatch of retired ID: exit=%d response=%+v failure=%+v", code, response, failure)
	}
	if _, err = os.Lstat(filepath.Join(fixture.root, "tasks", td.TaskID)); !os.IsNotExist(err) {
		t.Fatalf("dispatch recreated the retired task directory: %v", err)
	}
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 0)
}

// TestContinueRefusedAtInspectionProjectsPredecessorPruned is a projection
// check: it renders the result shape tasklifecycle's projectCreationContext
// returns for a worker-refused retired predecessor (proven there by
// TestProjectCreationReportsOnlyProvenInspectionRefusal) and requires the
// public response to match the eager retired-predecessor contract.
func TestContinueRefusedAtInspectionProjectsPredecessorPruned(t *testing.T) {
	predecessor := strings.Repeat("b", 32)
	observed := tasklifecycle.ContinuationResult{
		PredecessorID: predecessor,
		Dispatch: &tasklifecycle.DispatchResult{
			TaskID: strings.Repeat("c", 32), Record: tasklifecycle.RecordAbsent, Phase: tasklifecycle.DispatchPredecessor,
			Failure: admission.WithStage("resolve-predecessor", fmt.Errorf("%w: task %s", task.ErrTaskPruned, predecessor)),
		},
	}
	result := continuationCommandResult(observed)
	var output bytes.Buffer
	if err := writeJSONResponse(&output, "continue", &result.response, result.err); err != nil {
		t.Fatal(err)
	}
	var response Response
	if err := json.Unmarshal(output.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	failure := response.Failure
	if result.code != 1 || response.TaskRecord != "not_created" || failure == nil || failure.Code != "predecessor_pruned" || failure.NextAction != "correct_request" {
		t.Fatalf("inspection-time retired predecessor: exit=%d response=%+v failure=%+v", result.code, response, failure)
	}
}
