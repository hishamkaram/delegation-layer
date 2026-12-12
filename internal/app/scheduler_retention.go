package app

import (
	"context"
	"fmt"
	"io"
	"maps"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host"
)

// schedulerRetention composes opt-in automatic task history retention for
// scheduler serve. Each run is the manual `tasks prune --apply` transaction,
// in-process, except that it requires the root bootstrap lease. The host owns
// cadence; this composition owns classification and the stderr summary.
func schedulerRetention(root string, a Arguments, deps Dependencies, stderr io.Writer) host.RetentionConfig {
	if a.SchedulerRetentionOlderThan == "" {
		return host.RetentionConfig{}
	}
	// A resident owner joins the supervisor client's pending close before it
	// reports, so no queue observation outlives the host's H lease.
	deps.SupervisorOptions.WaitForPendingClose = true
	return schedulerRetentionWith(root, a, deps, productionPruneEnvironment(deps), stderr)
}

func schedulerRetentionWith(root string, a Arguments, deps Dependencies, env pruneEnvironment, stderr io.Writer) host.RetentionConfig {
	prune := Arguments{
		Command: "tasks", TasksAction: "prune", Root: root,
		PruneOlderThan: a.SchedulerRetentionOlderThan, pruneAge: a.schedulerRetentionAge,
		PruneApply: true, pruneRequireBootstrap: true,
	}
	return host.RetentionConfig{OlderThan: a.SchedulerRetentionOlderThan, Run: func(ctx context.Context) host.RetentionRun {
		run := automaticRetentionRun(pruneTasksContext(ctx, prune, deps, env))
		if err := writeRetentionSummary(stderr, run); err != nil {
			// Like the scheduler runtime's event report, an unwritable
			// summary stops automatic retention rather than running unseen.
			run.Outcome, run.ReasonCode, run.NextAction = host.RetentionFault, "retention_report_failed", pruneNextReport
		}
		return run
	}}
}

// automaticRetentionRun classifies one prune result by its owner's guidance.
// A supplied control fact outranks the report's generic next action. A
// failure is skipped, not latched, only when its owner asks for a rerun and
// every leaf cause is lock contention (maintenance_busy): a joined independent
// failure or any per-task fault is a fault, because a retry marker must not
// hide it.
func automaticRetentionRun(result commandResult) host.RetentionRun {
	run := projectRetentionRun(result)
	run.Outcome = retentionOutcome(result, run)
	if run.Outcome != host.RetentionFault {
		return run
	}
	if report := result.response.TaskPrune; run.ReasonCode == "" && report != nil && len(report.Faults) > 0 {
		run.ReasonCode = report.Faults[0].ReasonCode
	}
	if run.ReasonCode == "" {
		run.ReasonCode = "retention_run_failed"
	}
	run.NextAction = pruneNextReport
	return run
}

// projectRetentionRun copies the prune report's counts and guidance; the
// owner's control fact, when present, replaces the report's guidance.
func projectRetentionRun(result commandResult) host.RetentionRun {
	var run host.RetentionRun
	if report := result.response.TaskPrune; report != nil {
		run.Counts = host.RetentionCounts(report.Counts)
		run.Refusals = maps.Clone(report.Refusals)
		run.NextAction, run.ReasonCode = report.NextAction, report.ReasonCode
		// The cutoff is this process's own RFC 3339 rendering; a report
		// without one leaves the zero time, which the wire omits.
		if cutoff, err := time.Parse(time.RFC3339Nano, report.Cutoff); err == nil {
			run.Cutoff = cutoff
		}
	}
	if fact := result.response.ControlFact; fact != nil {
		run.ReasonCode, run.NextAction = fact.ReasonCode, fact.NextAction
	}
	return run
}

// retentionOutcome decides the outcome. Any task fault, and any failure
// joined to an interruption (which exits 1), outranks retry guidance.
func retentionOutcome(result commandResult, run host.RetentionRun) string {
	report := result.response.TaskPrune
	clean := report == nil || report.Counts.Faulted == 0
	switch {
	case result.code == 0:
		return host.RetentionCompleted
	case result.code == 3 && clean && report != nil && report.Interrupted:
		return host.RetentionInterrupted
	case result.code == 3 && clean && run.ReasonCode != "":
		return host.RetentionSkipped
	case result.code == 1 && clean && run.NextAction == pruneNextRerun && pruneBusyOnly(result.err):
		return host.RetentionSkipped
	}
	return host.RetentionFault
}

func writeRetentionSummary(stderr io.Writer, run host.RetentionRun) error {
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
