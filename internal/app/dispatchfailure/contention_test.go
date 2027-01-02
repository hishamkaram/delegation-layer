package dispatchfailure_test

import (
	"errors"
	"strings"
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

// Every command that needs the supervisor can meet a start that another command
// still runs, at whichever stage it first needs the supervisor.
func TestStartInProgressAdvisesRetryOnlyForATaskThatWasNotCreated(t *testing.T) {
	stages := []string{"start-supervisor", "prepare-workspace", "resolve-continuation-supervisor"}
	for _, stage := range stages {
		for record, next := range map[string]string{"not_created": "retry_later", "created": "check_status", "unknown": "stop_and_report"} {
			t.Run(stage+"/"+record, func(t *testing.T) {
				cause := admissionfailure.WithStage(stage, startcontention.InProgress(task.ErrLockBusy))
				got := dispatchfailure.Classify(cause, record)
				want := failureview.Failure{Code: "supervisor_setup_failed", ReasonCode: "supervisor_start_in_progress", Stage: stage, NextAction: next}
				if got != want {
					t.Fatalf("failure = %+v, want %+v", got, want)
				}
			})
		}
	}
}

// Only an answer that allows a retry may tell the reader to run the command again.
func TestStartInProgressMessageMatchesItsNextAction(t *testing.T) {
	const fact, again, check = "Another command is still starting the supervisor for this state root.", "Run the same command again.", "Check the original task ID before resubmitting."
	cause := admissionfailure.WithStage("start-supervisor", startcontention.InProgress(task.ErrLockBusy))
	for record, advice := range map[string]struct{ want, reject string }{
		"not_created": {again, check}, "unknown": {check, again}, "created": {check, again},
	} {
		t.Run(record, func(t *testing.T) {
			shown := dispatchfailure.PublicError(dispatchfailure.Classify(cause, record), cause)
			if shown == nil || !strings.Contains(shown.Error(), fact+" "+advice.want) || strings.Contains(shown.Error(), advice.reject) {
				t.Fatalf("message = %v", shown)
			}
		})
	}
}

func TestStartInProgressBesideAFaultStops(t *testing.T) {
	for name, fault := range map[string]error{"storage": errors.New("store read failed"), "workspace": workspace.ErrBusy} {
		t.Run(name, func(t *testing.T) {
			cause := admissionfailure.WithStage("start-supervisor", errors.Join(startcontention.InProgress(task.ErrLockBusy), fault))
			if got := dispatchfailure.Classify(cause, "not_created"); got.NextAction != "stop_and_report" || got.ReasonCode == "supervisor_start_in_progress" {
				t.Fatalf("an independent fault was reported as a start in progress: %+v", got)
			}
		})
	}
}

// Another lock that is busy says nothing about a supervisor start.
func TestOrdinaryLockContentionStaysAFailedSetup(t *testing.T) {
	got := dispatchfailure.Classify(admissionfailure.WithStage("start-supervisor", task.ErrLockBusy), "not_created")
	if got.Code != "supervisor_setup_failed" || got.ReasonCode == "supervisor_start_in_progress" || got.NextAction != "stop_and_report" {
		t.Fatalf("ordinary lock contention advised a retry: %+v", got)
	}
}
