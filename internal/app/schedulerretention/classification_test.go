package schedulerretention

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/prunepolicy"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"

	taskprune "github.com/hishamkaram/delegation-layer/internal/app/prune"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
)

type classifiedInput struct {
	response controlresponse.Envelope
	code     int
	err      error
}

func TestAutomaticRetentionClassifiesEachPruneResult(t *testing.T) {
	prune := func(code int, report taskprune.Response, fact *controlresponse.ControlFact) classifiedInput {
		response := controlresponse.New("tasks")
		response.TaskPrune, response.ControlFact = &report, fact
		return classifiedInput{response: response, code: code}
	}
	// The production shape: apply joins the activation fact with a nil
	// reclamation count, and the fact wraps the lock contention.
	busy := errors.Join(&controlfact.ControlFactError{ResourceKind: "root", ReasonCode: "maintenance_busy", NextAction: prunepolicy.NextRerun, Cause: fmt.Errorf("maintenance lease: %w", task.ErrLockBusy)}, nil)
	busyFact := &controlresponse.ControlFact{ReasonCode: "maintenance_busy", NextAction: prunepolicy.NextRerun}
	failedWith := func(err error, report taskprune.Response) classifiedInput {
		result := prune(1, report, busyFact)
		result.err = err
		return result
	}
	for name, tc := range map[string]struct {
		result             classifiedInput
		outcome            string
		reason, nextAction string
	}{
		"complete": {result: prune(0, taskprune.Response{Complete: true}, nil), outcome: hostretention.Completed},
		"transition pending": {
			result:  prune(3, taskprune.Response{ReasonCode: "runtime_transition_pending", NextAction: prunepolicy.NextRerun}, nil),
			outcome: hostretention.Skipped, reason: "runtime_transition_pending", nextAction: prunepolicy.NextRerun,
		},
		"interrupted after a task fault": {
			result:  prune(3, taskprune.Response{Interrupted: true, NextAction: prunepolicy.NextRerun, Counts: taskprune.Counts{Faulted: 1}, Faults: []taskprune.Fault{{TaskID: "t", ReasonCode: "evidence_fault"}}}, nil),
			outcome: hostretention.Fault, reason: "evidence_fault", nextAction: prunepolicy.NextReport,
		},
		"interrupted then a close failure": {
			result: func() classifiedInput {
				result := prune(1, taskprune.Response{Interrupted: true, NextAction: prunepolicy.NextRerun}, nil)
				result.err = errors.New("close store")
				return result
			}(),
			outcome: hostretention.Fault, reason: "retention_run_failed", nextAction: prunepolicy.NextReport,
		},
		"interrupted": {
			result:  prune(3, taskprune.Response{Interrupted: true, NextAction: prunepolicy.NextRerun}, nil),
			outcome: hostretention.Interrupted, nextAction: prunepolicy.NextRerun,
		},
		// The report's generic action is stop_and_report; the owner's fact wins.
		"maintenance busy": {
			result:  failedWith(busy, taskprune.Response{NextAction: prunepolicy.NextReport}),
			outcome: hostretention.Skipped, reason: "maintenance_busy", nextAction: prunepolicy.NextRerun,
		},
		// A close failure joined to the retryable fact must not be retried away.
		"maintenance busy joined with a close failure": {
			result:  failedWith(errors.Join(busy, errors.New("close store")), taskprune.Response{NextAction: prunepolicy.NextReport}),
			outcome: hostretention.Fault, reason: "maintenance_busy", nextAction: prunepolicy.NextReport,
		},
		"maintenance busy after a task fault": {
			result:  failedWith(busy, taskprune.Response{NextAction: prunepolicy.NextReport, Counts: taskprune.Counts{Faulted: 1}}),
			outcome: hostretention.Fault, reason: "maintenance_busy", nextAction: prunepolicy.NextReport,
		},
		"checkpoint refusal joined with a close failure": {
			result: func() classifiedInput {
				fact := &controlfact.ControlFactError{
					ResourceKind: "scheduler", FactKind: "policy", Name: "retention",
					ReasonCode: "retention_start_unconfirmed", NextAction: "review_retirement_evidence", Cause: errors.New("checkpoint"),
				}
				result := prune(1, taskprune.Response{}, &controlresponse.ControlFact{ReasonCode: fact.ReasonCode, NextAction: fact.NextAction})
				result.err = errors.Join(fact, errors.New("close"))
				return result
			}(),
			outcome: hostretention.Fault, reason: "retention_start_unconfirmed", nextAction: prunepolicy.NextReport,
		},
		"evidence fault": {
			result:  prune(1, taskprune.Response{NextAction: prunepolicy.NextReport}, &controlresponse.ControlFact{ReasonCode: "evidence_fault", NextAction: prunepolicy.NextReport}),
			outcome: hostretention.Fault, reason: "evidence_fault", nextAction: prunepolicy.NextReport,
		},
		"failure before a report": {
			result:  classifiedInput{response: controlresponse.New("tasks"), code: 1, err: errors.New("root unreadable")},
			outcome: hostretention.Fault, reason: "retention_run_failed", nextAction: prunepolicy.NextReport,
		},
	} {
		t.Run(name, func(t *testing.T) {
			run := Classify(tc.result.response, tc.result.code, tc.result.err)
			if run.Outcome != tc.outcome || run.ReasonCode != tc.reason || run.NextAction != tc.nextAction {
				t.Fatalf("run = %+v, want outcome=%s reason=%s next=%s", run, tc.outcome, tc.reason, tc.nextAction)
			}
		})
	}
}
