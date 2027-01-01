package maintenance

import (
	"context"
	"errors"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueidentity"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
)

// MaintenanceAssessment is derived evidence, never transition authority. The
// caller owns its queue observation and must repeat inspection under the
// existing mutation leases before replacing a supervisor.
type MaintenanceAssessment struct {
	Readiness    string
	ActiveWork   string
	FirstBlocker *MaintenanceBlocker
}

// MaintenanceBlocker contains only validated control metadata, never error
// text, executable paths, provider output or a reusable numeric queue address.
type MaintenanceBlocker struct {
	Kind        string `json:"kind"`
	TaskID      string `json:"task_id,omitempty"`
	OperationID string `json:"operation_id,omitempty"`
	// Entry names a refused entry by its escaped path inside the state root.
	Entry      string              `json:"entry,omitempty"`
	QueueState queueprotocol.State `json:"queue_state,omitempty"`
	ReasonCode string              `json:"reason_code"`
	NextAction string              `json:"next_action"`
}

func Combine(assessment MaintenanceAssessment, queueErr, rootErr error) (MaintenanceAssessment, error) {
	if rootErr == nil {
		return assessment, queueErr
	}
	if queueErr != nil && !MaintenanceBusy(queueErr) {
		return assessment, errors.Join(queueErr, rootErr)
	}
	if !MaintenanceBusy(rootErr) {
		assessment.Readiness = "unknown"
		assessment.FirstBlocker = RuntimeMaintenanceBlocker(rootErr, false)
	} else if assessment.Readiness == "clear" {
		assessment.Readiness = "blocked"
		assessment.FirstBlocker = RuntimeMaintenanceBlocker(rootErr, true)
	}
	cause := errors.Join(queueErr, rootErr)
	if entryrefusal.Of(rootErr) != nil {
		// Queued work ends by itself and stays visible as ActiveWork. The
		// entry does not, so it alone is to blame.
		cause = rootErr
	}
	return assessment, &MaintenanceError{Assessment: assessment, Cause: cause}
}

func RuntimeMaintenanceBlocker(cause error, busy bool) *MaintenanceBlocker {
	if reason, interrupted := MaintenanceObservationInterrupted(cause); interrupted {
		// No resource is blamed: this observation's own context ended before
		// a decision. An unmarked deadline from an inner step stays a fault.
		// A deadline may be repeated; the surface names its exact retry.
		next := "retry_later"
		if reason == MaintenanceCanceledReason {
			next = "stop_and_report"
		}
		return &MaintenanceBlocker{Kind: "observation", ReasonCode: reason, NextAction: next}
	}
	var classified *MaintenanceError
	if busy && errors.As(cause, &classified) && classified.Assessment.FirstBlocker != nil {
		copy := *classified.Assessment.FirstBlocker
		return &copy
	}
	if blocker := factBlocker(cause); blocker != nil {
		return blocker
	}
	blocker := &MaintenanceBlocker{Kind: "observation", ReasonCode: "runtime_evidence_unreadable", NextAction: "stop_and_report"}
	var resource *RuntimeMaintenanceError
	if errors.As(cause, &resource) {
		blocker.Kind = resource.Kind
		if resource.Kind == "task" {
			blocker.TaskID = resource.ID
		} else {
			blocker.OperationID = resource.ID
		}
	}
	if busy && errors.Is(cause, task.ErrLockBusy) {
		blocker.ReasonCode, blocker.NextAction = "owner_busy", "wait_for_legacy_work"
		return blocker
	}
	if busy {
		blocker.ReasonCode = "runtime_closure_unproven"
		blocker.NextAction = "wait_for_legacy_work"
		if blocker.Kind == "task" {
			blocker.NextAction = "human_review_task"
		}
	}
	return blocker
}

// factBlocker names the record or entry that the owner's own public fact
// blames, or returns nil when no such fact covers the whole cause.
func factBlocker(cause error) *MaintenanceBlocker {
	if refused := entryrefusal.Of(cause); refused != nil {
		return &MaintenanceBlocker{Kind: refused.ResourceKind, Entry: refused.Name, ReasonCode: refused.ReasonCode, NextAction: refused.NextAction}
	}
	var fact *controlfact.ControlFactError
	if !errors.As(cause, &fact) || !fact.HoldsFor(cause) || !prooferr.AllErrorCauses(cause, func(err error) bool { return prooferr.DecisionIs(err, task.ErrEvidenceFault) }) {
		return nil
	}
	blocker := &MaintenanceBlocker{Kind: fact.ResourceKind, ReasonCode: fact.ReasonCode, NextAction: fact.NextAction}
	if fact.ResourceKind == "task" {
		blocker.TaskID = fact.ResourceID
	} else {
		blocker.OperationID = fact.ResourceID
	}
	return blocker
}

// MaintenanceError retains the owner's actual causes alongside a bounded
// immutable projection. Joined faults must still be classified independently.
type MaintenanceError struct {
	Assessment MaintenanceAssessment
	Cause      error
}

func (e *MaintenanceError) Error() string {
	return "private supervisor maintenance is " + e.Assessment.Readiness
}
func (e *MaintenanceError) Unwrap() error { return e.Cause }

type maintenanceFact struct {
	job    queuestatus.Job
	taskID string
	err    error
}

func maintenanceQueueFact(rootID string, job queuestatus.Job, labels map[string]int, seen map[int64]bool) maintenanceFact {
	fact := maintenanceFact{job: job}
	if job.ID < 0 || seen[job.ID] {
		fact.err = task.ErrEvidenceFault
	}
	if job.Label == nil {
		return fact
	}
	id, managed, _, err := queueidentity.TaskID(*job.Label, rootID)
	fact.err = errors.Join(fact.err, err)
	if managed {
		fact.taskID = id
		if labels[*job.Label] != 1 {
			fact.err = prooferr.Classify(task.ErrEvidenceFault, fact.err)
		}
	}
	return fact
}

func interruptedMaintenance(err error, facts []maintenanceFact, jobs []queuestatus.Job) (MaintenanceAssessment, error) {
	_, previous := classifyMaintenance(facts)
	return UnknownMaintenance(errors.Join(previous, err), QueueActivity(jobs))
}

func UnknownMaintenance(err error, activity string) (MaintenanceAssessment, error) {
	assessment := MaintenanceAssessment{Readiness: "unknown", ActiveWork: activity, FirstBlocker: &MaintenanceBlocker{Kind: "observation", ReasonCode: "observation_failed", NextAction: "stop_and_report"}}
	return assessment, &MaintenanceError{Assessment: assessment, Cause: err}
}

// QueueActivity reports positive activity separately from an unknown state.
func QueueActivity(jobs []queuestatus.Job) string {
	activity := "none"
	for _, job := range jobs {
		activity = queueActivityAfter(activity, job.State)
	}
	return activity
}

func queueActivityAfter(activity string, state queueprotocol.State) string {
	switch state {
	case queueprotocol.StateQueued, queueprotocol.StateStashed, queueprotocol.StateRunning:
		return "present"
	case queueprotocol.StateEnded:
		return activity
	case queueprotocol.StateUnknown:
	default:
	}
	if activity == "present" {
		return activity
	}
	return "unknown"
}

func classifyMaintenance(facts []maintenanceFact) (MaintenanceAssessment, error) {
	assessment := MaintenanceAssessment{Readiness: "clear", ActiveWork: "none"}
	var cause error
	for _, fact := range facts {
		assessment.ActiveWork = queueActivityAfter(assessment.ActiveWork, fact.job.State)
	}
	for _, fact := range facts {
		blocker, err := classifyMaintenanceFact(fact)
		if err == nil {
			continue
		}
		if !MaintenanceBusy(err) {
			if assessment.Readiness != "unknown" {
				assessment.FirstBlocker = &blocker
			}
			assessment.Readiness = "unknown"
		} else if assessment.Readiness == "clear" {
			assessment.Readiness = "blocked"
			assessment.FirstBlocker = &blocker
		}
		cause = errors.Join(cause, err)
	}
	return assessment, cause
}

func classifyMaintenanceFact(fact maintenanceFact) (MaintenanceBlocker, error) {
	blocker := MaintenanceBlocker{Kind: "queue", TaskID: fact.taskID, QueueState: fact.job.State}
	if fact.err != nil {
		var detail *MaintenanceError
		if errors.As(fact.err, &detail) && detail.Assessment.FirstBlocker != nil {
			blocker = *detail.Assessment.FirstBlocker
			blocker.QueueState = fact.job.State
		}
		if blocker.ReasonCode == "" || !MaintenanceBusy(fact.err) {
			blocker.Kind = "evidence"
			blocker.ReasonCode = "evidence_unreadable"
			blocker.NextAction = "stop_and_report"
		}
		return blocker, fact.err
	}
	switch fact.job.State {
	case queueprotocol.StateEnded:
		return MaintenanceBlocker{}, nil
	case queueprotocol.StateQueued, queueprotocol.StateStashed, queueprotocol.StateRunning:
		blocker.ReasonCode = "queue_work_present"
		blocker.NextAction = "wait_for_legacy_work"
		return blocker, pueue.ErrPrivateSupervisorMigrationBusy
	case queueprotocol.StateUnknown:
		blocker.ReasonCode = "queue_state_unknown"
		blocker.NextAction = "stop_and_report"
		return blocker, queueprotocol.ErrUnknown
	default:
		blocker.ReasonCode = "queue_state_invalid"
		blocker.NextAction = "stop_and_report"
		return blocker, task.ErrEvidenceFault
	}
}

// MaintenanceBusy classifies the entire error, including teardown. A busy
// marker cannot hide a joined storage, identity, unlock or observation fault.
func MaintenanceBusy(err error) bool {
	var diagnostic *MaintenanceError
	if errors.As(err, &diagnostic) && diagnostic.Assessment.Readiness == "unknown" {
		return false
	}
	marker := prooferr.DecisionIs(err, pueue.ErrPrivateSupervisorMigrationBusy) || prooferr.DecisionIs(err, grouprecord.ErrGroupMigrationBusy) || errors.Is(err, ErrRuntimeQuiescenceBusy) || errors.Is(err, guardianclosure.ErrProofPending) || errors.Is(err, task.ErrLockBusy)
	return marker && !taskdir.CleanupFault(err) && prooferr.AllErrorCauses(err, maintenanceBusyCause)
}

// maintenanceBusyCause admits one leaf of a busy maintenance observation,
// including the recognized migration wrappers that accompany it.
func maintenanceBusyCause(cause error) bool {
	return prooferr.DecisionIs(cause, pueue.ErrPrivateSupervisorMigrationBusy) || prooferr.DecisionIs(cause, grouprecord.ErrGroupMigrationBusy) || errors.Is(cause, ErrRuntimeQuiescenceBusy) || errors.Is(cause, guardianclosure.ErrProofPending) || errors.Is(cause, task.ErrLockBusy) || prooferr.DecisionIs(cause, queueprotocol.ErrPrivateSupervisorMigrationRequired) || prooferr.DecisionIs(cause, grouprecord.ErrGroupMigrationRequired)
}

// Maintenance interruption reason codes. The observation ran out of its
// caller's time or was canceled before it reached a decision; it says
// nothing about any resource it had not yet inspected.
const (
	MaintenanceDeadlineReason = "observation_deadline_exceeded"
	MaintenanceCanceledReason = "observation_canceled"
)

// MaintenanceInterruption classifies the entire error. It reports a reason
// only when every cause is the observation's own deadline or cancellation, a
// busy resource, or a recognized migration wrapper, and at least one cause is
// an interruption. Any joined fault, including cleanup, is not interruption.
// Cancellation wins over a deadline because nothing should repeat it.
func MaintenanceInterruption(err error) (string, bool) {
	if err == nil || taskdir.CleanupFault(err) {
		return "", false
	}
	if !prooferr.AllErrorCauses(err, func(cause error) bool {
		return maintenanceInterruptionCause(cause) || maintenanceBusyCause(cause)
	}) {
		return "", false
	}
	switch {
	case errors.Is(err, context.Canceled):
		return MaintenanceCanceledReason, true
	case errors.Is(err, context.DeadlineExceeded):
		return MaintenanceDeadlineReason, true
	}
	return "", false
}

func maintenanceInterruptionCause(cause error) bool {
	return errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, context.Canceled)
}

func TaskMaintenancePending(id, reason string, cause error) error {
	assessment := MaintenanceAssessment{Readiness: "blocked", ActiveWork: "none", FirstBlocker: &MaintenanceBlocker{Kind: "task", TaskID: id, ReasonCode: reason, NextAction: "human_review_task"}}
	return &MaintenanceError{Assessment: assessment, Cause: cause}
}

// InspectQueue collects queue facts and asks the caller to inspect only
// uniquely identified, managed rows that have ended.
func InspectQueue(ctx context.Context, rootID string, jobs []queuestatus.Job, inspectEnded func(queuestatus.Job) error) (MaintenanceAssessment, error) {
	if err := ctx.Err(); err != nil {
		return UnknownMaintenance(err, QueueActivity(jobs))
	}
	facts := make([]maintenanceFact, 0, len(jobs))
	labels, seen := queueidentity.LabelCounts(jobs), make(map[int64]bool, len(jobs))
	for _, job := range jobs {
		if err := ctx.Err(); err != nil {
			return interruptedMaintenance(err, facts, jobs)
		}
		fact := maintenanceQueueFact(rootID, job, labels, seen)
		seen[job.ID] = true
		if fact.err == nil && fact.taskID != "" && job.State == queueprotocol.StateEnded {
			fact.err = inspectEnded(job)
		}
		facts = append(facts, fact)
	}
	if err := ctx.Err(); err != nil {
		return interruptedMaintenance(err, facts, jobs)
	}
	assessment, cause := classifyMaintenance(facts)
	if cause != nil {
		return assessment, &MaintenanceError{Assessment: assessment, Cause: cause}
	}
	return assessment, nil
}

func AuxiliaryMaintenancePending(kind, id, reason, action string) error {
	assessment := MaintenanceAssessment{Readiness: "blocked", ActiveWork: "none", FirstBlocker: &MaintenanceBlocker{Kind: kind, OperationID: id, ReasonCode: reason, NextAction: action}}
	return &MaintenanceError{Assessment: assessment, Cause: ErrRuntimeQuiescenceBusy}
}

func InspectionSettlementPending(cause error) bool {
	var pending *MaintenanceError
	if !MaintenanceBusy(cause) || !errors.As(cause, &pending) || pending.Assessment.FirstBlocker == nil {
		return false
	}
	blocker := pending.Assessment.FirstBlocker
	return blocker.Kind == "inspection" && blocker.ReasonCode == "inspection_closure_unproven" && blocker.NextAction == "settle_inspection"
}
