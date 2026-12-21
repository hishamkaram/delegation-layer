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

	"github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/recheckcommand"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedcase"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/retirementtest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuecmd"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// settle and recheck act on a task they already opened. A task retired after
// that open is reported as task_pruned, not as a raw missing-file error.
func TestSettleAndRecheckReportTaskRetiredAfterOpen(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	retirementtest.CloseLifetime(t, td, lifetimerecord.LifetimeTerminationBudget)
	retirementtest.EnableRetention(t, store)
	retirementtest.RetireClosed(t, store, td.TaskID)
	var fact *controlfact.ControlFactError
	if _, err := taskSettlement(Dependencies{}).Locked(t.Context(), commandinput.Values{TaskID: td.TaskID}, store, td); !errors.As(err, &fact) || fact.ReasonCode != "task_pruned" || fact.NextAction != "none" {
		t.Fatalf("settle of task retired after open = %v, want the task_pruned fact", err)
	}
	result := commandOutcome(recheckcommand.Run(controlresponse.New("recheck"), store, td, predicate.Default()))
	if result.code != 1 || result.response.ControlFact == nil || result.response.ControlFact.ReasonCode != "task_pruned" || result.response.ControlFact.NextAction != "none" {
		t.Fatalf("recheck of task retired after open: exit=%d response=%+v", result.code, result.response)
	}
}

func TestContinueRetiredPredecessorIsPredecessorPruned(t *testing.T) {
	fixture := newRecordedEnvironmentFixture(t, recordedcase.All()[0])
	store, err := openStore(fixture.root, fixture.deps.storeDependencies(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	td, _ := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("b", 32), false, nil)
	retirementtest.Retire(t, store, td)
	code, response := runBriefContinuation(t, fixture, td.TaskID, filepath.Join(fixture.workspace, "missing-override.md"))
	failure := response.Failure
	if code != 1 || response.TaskRecord != "not_created" || failure == nil || failure.Code != "predecessor_pruned" || failure.Stage != "load-predecessor" || failure.NextAction != "correct_request" {
		t.Fatalf("continue of retired predecessor: exit=%d response=%+v failure=%+v", code, response, failure)
	}
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 0)
}

func TestDispatchRetiredExplicitIDIsTaskPrunedWithoutLaunch(t *testing.T) {
	fixture := newRecordedEnvironmentFixture(t, recordedcase.All()[0])
	store, err := openStore(fixture.root, fixture.deps.storeDependencies(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	td, _ := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("b", 32), false, nil)
	retirementtest.Retire(t, store, td)
	brief := filepath.Join(fixture.workspace, "fresh.md")
	if err = os.WriteFile(brief, []byte("fresh work"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--root", fixture.root, "--pueue-config", fixture.supervisor.Binding().ConfigPath, "dispatch", "--id", td.TaskID, "--provider", fixture.testCase.Provider, "--brief", brief, "--cwd", fixture.workspace, "--permission", fixture.testCase.Mode, "--budget", "1m0s", "--json"}
	if fixture.testCase.Model != "" {
		args = append(args, "--model", fixture.testCase.Model)
	}
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr, fixture.deps)
	var response controlresponse.Envelope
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
	observed := continuecmd.ContinuationResult{
		PredecessorID: predecessor,
		Dispatch: &dispatchresult.DispatchResult{
			TaskID: strings.Repeat("c", 32), Record: dispatchresult.RecordAbsent, Phase: dispatchresult.DispatchPredecessor,
			Failure: failure.WithStage("resolve-predecessor", fmt.Errorf("%w: task %s", taskretirement.ErrTaskPruned, predecessor)),
		},
	}
	result := continuationCommandResult(observed)
	var output bytes.Buffer
	if err := responsejson.WriteResponse(&output, "continue", &result.response, result.err); err != nil {
		t.Fatal(err)
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	failure := response.Failure
	if result.code != 1 || response.TaskRecord != "not_created" || failure == nil || failure.Code != "predecessor_pruned" || failure.NextAction != "correct_request" {
		t.Fatalf("inspection-time retired predecessor: exit=%d response=%+v failure=%+v", result.code, response, failure)
	}
}
