package schedulerretention

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/prunepolicy"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Config wires the host cadence to one invocation, including its stderr policy.
func Config(olderThan string, execute func(context.Context, func(context.Context) error) (controlresponse.Envelope, int, error), stderr io.Writer) hostretention.Config {
	return hostretention.Config{OlderThan: olderThan, Run: func(ctx context.Context, beforeApply func(context.Context) error) hostretention.Run {
		run := Classify(execute(ctx, beforeApply))
		if err := writeRetentionSummary(stderr, run); err != nil {
			// Like the scheduler runtime's event report, an unwritable
			// summary stops automatic retention rather than running unseen.
			run.Outcome, run.ReasonCode, run.NextAction = hostretention.Fault, "retention_report_failed", prunepolicy.NextReport
		}
		return run
	}}
}

// Classify classifies one prune result by its owner's guidance.
// A supplied control fact outranks the report's generic next action. A
// failure is skipped, not latched, only when its owner asks for a rerun and
// every leaf cause is lock contention (maintenance_busy): a joined independent
// failure or any per-task fault is a fault, because a retry marker must not
// hide it.
func Classify(response controlresponse.Envelope, code int, cause error) hostretention.Run {
	run := projectRetentionRun(response)
	run.Outcome = retentionOutcome(response, code, cause, run)
	if run.Outcome != hostretention.Fault {
		return run
	}
	if report := response.TaskPrune; run.ReasonCode == "" && report != nil && len(report.Faults) > 0 {
		run.ReasonCode = report.Faults[0].ReasonCode
	}
	if run.ReasonCode == "" {
		run.ReasonCode = "retention_run_failed"
	}
	// A single checkpoint refusal carries the scheduler's recovery action.
	// Never inherit it from just one branch of a joined failure.
	fact, ok := errors.AsType[*controlfact.ControlFactError](cause)
	if !ok || !prooferr.ExactCause(cause, fact) || fact.ReasonCode != hostretention.StartUnconfirmed ||
		fact.NextAction != hostretention.ReviewEvidence || run.NextAction != fact.NextAction {
		run.NextAction = prunepolicy.NextReport
	}
	return run
}

// projectRetentionRun copies the prune report's counts and guidance; the
// owner's control fact, when present, replaces the report's guidance.
func projectRetentionRun(response controlresponse.Envelope) hostretention.Run {
	var run hostretention.Run
	if report := response.TaskPrune; report != nil {
		run.Counts = hostretention.Counts(report.Counts)
		run.Refusals = maps.Clone(report.Refusals)
		run.NextAction, run.ReasonCode = report.NextAction, report.ReasonCode
		// The cutoff is this process's own RFC 3339 rendering; a report
		// without one leaves the zero time, which the wire omits.
		if cutoff, err := time.Parse(time.RFC3339Nano, report.Cutoff); err == nil {
			run.Cutoff = cutoff
		}
	}
	if fact := response.ControlFact; fact != nil {
		run.ReasonCode, run.NextAction = fact.ReasonCode, fact.NextAction
	}
	return run
}

// retentionOutcome decides the outcome. Any task fault, and any failure
// joined to an interruption (which exits 1), outranks retry guidance.
func retentionOutcome(response controlresponse.Envelope, code int, cause error, run hostretention.Run) string {
	report := response.TaskPrune
	clean := report == nil || report.Counts.Faulted == 0
	switch {
	case code == 0:
		return hostretention.Completed
	case code == 3 && clean && report != nil && report.Interrupted:
		return hostretention.Interrupted
	case code == 3 && clean && run.ReasonCode != "":
		return hostretention.Skipped
	case code == 1 && clean && run.NextAction == prunepolicy.NextRerun && prunepolicy.BusyOnly(cause):
		return hostretention.Skipped
	}
	return hostretention.Fault
}

func writeRetentionSummary(stderr io.Writer, run hostretention.Run) error {
	line := fmt.Sprintf("delegate: task retention outcome=%s retired=%d reclaimed=%d refused=%d cleanup_pending=%d faulted=%d",
		run.Outcome, run.Counts.Retired, run.Counts.Reclaimed, run.Counts.Refused, run.Counts.CleanupPending, run.Counts.Faulted)
	if run.ReasonCode != "" {
		line += " reason_code=" + run.ReasonCode
	}
	if run.NextAction != "" {
		line += " next_action=" + run.NextAction
	}
	_, err := io.WriteString(stderr, line+"\n")
	return err
}
