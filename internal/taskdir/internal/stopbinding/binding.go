package stopbinding

import (
	"errors"
	"reflect"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// A malformed task or receipt depends on the task directory alone. A
// mismatch between it and a stop record depends on both directories.
type stopTaskRecordError struct {
	error
	compared bool
}

func (e *stopTaskRecordError) Unwrap() error { return e.error }

// Only after reading a request can its required task records be missing.
// In that case the request is the positive evidence, not the absent file.
func DependencyError(err error) error {
	if task.RecordAbsent(err) {
		return prooferr.Classify(task.ErrEvidenceFault, err)
	}
	return &stopTaskRecordError{error: err}
}

func TaskFailure(err error) error {
	return &stopTaskRecordError{error: err}
}

// RefusalScope names the directories whose evidence the refusal depends on.
func RefusalScope(err error) (stopDir, taskDir bool) {
	var dependency *stopTaskRecordError
	if !errors.As(err, &dependency) {
		return true, false
	}
	return dependency.compared, true
}

type Identity struct{ RootID, TaskID, RequestID, SpecSHA256, MetaSHA256 string }

func (i Identity) Request(req *taskspec.TaskRecord, cause, label string, supervisor supervisorref.SupervisorRef, timestamp func() string) (*stoprecord.StopRequestRecord, error) {
	budget, err := req.ExecutionBudget()
	if err != nil {
		return nil, err
	}
	return &stoprecord.StopRequestRecord{SchemaVersion: task.SchemaVersion, RootID: i.RootID, TaskID: i.TaskID, SpecSHA256: i.SpecSHA256, MetaSHA256: i.MetaSHA256, Label: label, Supervisor: supervisor, RequestID: i.RequestID, Cause: cause, BudgetNanos: req.BudgetNanos, BudgetUnlimited: budget.Unlimited(), RequestedAt: timestamp()}, nil
}

func (i Identity) Match(r *stoprecord.StopRequestRecord, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord) error {
	if err := matchStopExecutionBudget(req, r); err != nil {
		return err
	}
	if r.RequestID != i.RequestID || r.RootID != i.RootID || r.TaskID != i.TaskID {
		return taskfault.ErrIdentityMismatch
	}
	if r.SpecSHA256 != i.SpecSHA256 || r.MetaSHA256 != i.MetaSHA256 || r.Supervisor != meta.SupervisorConfig {
		return &stopTaskRecordError{error: taskfault.ErrIdentityMismatch, compared: true}
	}

	return nil
}

func MatchTarget(id int64, receipt *supervisorreceipt.SupervisorReceipt) error {
	if id != receipt.NumericTaskID {
		return &stopTaskRecordError{error: taskfault.ErrIdentityMismatch, compared: true}
	}
	return nil
}

func ClassifyExisting(existing, candidate *stoprecord.StopRequestRecord) error {
	if existing.Cause != candidate.Cause || existing.Deadline != candidate.Deadline {
		return task.ErrRequestConflict
	}
	return task.ErrStopAlreadyRequested
}

func ValidatePreparation(requestID, cause string) error {
	// Automatic abandonment requires the conditional admission/lifetime/run
	// transaction; the general stop path cannot assert never-started facts.
	if cause == stoprecord.StopCauseAutomaticAbandonment {
		return task.ErrInvalidPermit
	}
	return stoprecord.ValidateStopRequestID(requestID)
}

type Evidence struct {
	Request *stoprecord.StopRequestRecord
	Digest  string
	Receipt *supervisorreceipt.SupervisorReceipt
}

type sideRecord struct {
	rootID, taskID, specSHA256, metaSHA256, label, requestID, requestSHA256 string
	supervisor                                                              *supervisorref.SupervisorRef
	numeric                                                                 *int64
}

func (e Evidence) match(r sideRecord) error {
	request := e.Request
	if r.rootID != request.RootID || r.taskID != request.TaskID || r.specSHA256 != request.SpecSHA256 || r.metaSHA256 != request.MetaSHA256 || r.label != request.Label ||
		r.requestID != request.RequestID || r.requestSHA256 != e.Digest || r.supervisor == nil || *r.supervisor != request.Supervisor || r.numeric == nil {
		return taskfault.ErrIdentityMismatch
	}
	return MatchTarget(*r.numeric, e.Receipt)
}

func (e Evidence) MatchReply(r *stoprecord.StopReplyRecord) error {
	return e.match(sideRecord{
		rootID: r.RootID, taskID: r.TaskID, specSHA256: r.SpecSHA256, metaSHA256: r.MetaSHA256, label: r.Label,
		requestID: r.RequestID, requestSHA256: r.RequestSHA256, supervisor: r.Supervisor, numeric: r.NumericTaskID,
	})
}

func SameReply(old *stoprecord.StopReplyRecord, r stoprecord.StopReplyRecord) bool {
	r.RepliedAt = old.RepliedAt
	return reflect.DeepEqual(old, &r)
}

func (e Evidence) MatchObservation(r *stoprecord.StopObservedRecord) error {
	return e.match(sideRecord{
		rootID: r.RootID, taskID: r.TaskID, specSHA256: r.SpecSHA256, metaSHA256: r.MetaSHA256, label: r.Label,
		requestID: r.RequestID, requestSHA256: r.RequestSHA256, supervisor: r.Supervisor, numeric: r.NumericTaskID,
	})
}

func SameObservation(old *stoprecord.StopObservedRecord, r stoprecord.StopObservedRecord) bool {
	r.ObservedAt = old.ObservedAt
	return reflect.DeepEqual(old, &r)
}

func (e Evidence) NewReply(id string, facts stoprecord.StopReplyFacts, timestamp func() string) (stoprecord.StopReplyRecord, error) {
	request, digest, receipt := e.Request, e.Digest, e.Receipt
	if request == nil || receipt == nil || facts.NumericTaskID != receipt.NumericTaskID {
		return stoprecord.StopReplyRecord{}, taskfault.ErrIdentityMismatch
	}
	r := stoprecord.StopReplyRecord{SchemaVersion: task.SchemaVersion, RootID: request.RootID, TaskID: request.TaskID, SpecSHA256: request.SpecSHA256, MetaSHA256: request.MetaSHA256, Label: request.Label, Supervisor: &request.Supervisor, RequestID: id, RequestSHA256: digest, NumericTaskID: &facts.NumericTaskID, Action: facts.Action, Acknowledged: facts.Acknowledged, Message: facts.Message, RepliedAt: timestamp()}
	if err := stoprecord.ValidateStopReplyRecord(&r); err != nil {
		return stoprecord.StopReplyRecord{}, err
	}
	return r, nil
}

func (e Evidence) NewObservation(id string, facts stoprecord.StopObservationFacts, timestamp func() string) (stoprecord.StopObservedRecord, error) {
	request, digest, receipt := e.Request, e.Digest, e.Receipt
	if request == nil || receipt == nil || facts.NumericTaskID != receipt.NumericTaskID {
		return stoprecord.StopObservedRecord{}, taskfault.ErrIdentityMismatch
	}
	r := stoprecord.StopObservedRecord{SchemaVersion: task.SchemaVersion, RootID: request.RootID, TaskID: request.TaskID, SpecSHA256: request.SpecSHA256, MetaSHA256: request.MetaSHA256, Label: request.Label, Supervisor: &request.Supervisor, RequestID: id, RequestSHA256: digest, NumericTaskID: &facts.NumericTaskID, Terminated: facts.Terminated, State: facts.State, ObservedAt: timestamp()}
	if err := stoprecord.ValidateStopObservedRecord(&r); err != nil {
		return stoprecord.StopObservedRecord{}, err
	}
	return r, nil
}

func matchStopExecutionBudget(request *taskspec.TaskRecord, stop *stoprecord.StopRequestRecord) error {
	requested, requestErr := request.ExecutionBudget()
	recorded, stopErr := stop.ExecutionBudget()
	if requestErr != nil || stopErr != nil {
		return errors.Join(requestErr, stopErr)
	}
	if requested != recorded {
		return &stopTaskRecordError{error: taskfault.ErrIdentityMismatch, compared: true}
	}
	return nil
}
