package taskwait

import (
	"context"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	"github.com/hishamkaram/delegation-layer/internal/app/settlementview"
	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/targetabsence"
	taskreadiness "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/readiness"
)

// Report contains compact passive observations in requested ID order.
// Ready describes evidence readiness, not provider success or resumability.
type Report struct {
	Mode      string `json:"mode"`
	Satisfied bool   `json:"satisfied"`
	Tasks     []Item `json:"tasks"`
}

type Item struct {
	Settlement  *settlementview.Response       `json:"settlement,omitempty"`
	TaskID      string                         `json:"task_id"`
	Admission   string                         `json:"admission"`
	Liveness    string                         `json:"liveness"`
	Publication string                         `json:"publication"`
	Ready       bool                           `json:"ready"`
	Readiness   taskreadiness.PassiveReadiness `json:"readiness"`
	Status      string                         `json:"status,omitempty"`
	Failure     *failureview.Failure           `json:"failure,omitempty"`
}

// New prepares the report before the caller starts the poll deadline.
func New(all bool, count int) *Report {
	watch := &Report{Mode: "any", Tasks: make([]Item, 0, count)}
	if all {
		watch.Mode = "all"
	}

	return watch
}

// Pending is the placeholder before this ID is first observed.
func Pending(id string) Item {
	return Item{TaskID: id, Admission: "unknown", Liveness: "undetermined", Publication: "unknown", Readiness: taskreadiness.PassivePending}
}

// ReadRound observes every ID in order. A partial round never changes the
// satisfaction verdict, and its caller decides whether to disclose the sample.
func (watch *Report) ReadRound(ctx context.Context, reader taskreadiness.PassiveTaskReader) *ReadFault {
	ready, fault := observeWaitRound(ctx, reader, watch)
	if fault == nil {
		watch.Satisfied = ready > 0 && (watch.Mode == "any" || ready == len(watch.Tasks))
	}
	return fault
}

type ReadFault struct {
	TaskID string
	Code   string
	Err    error
}

func observeWaitRound(ctx context.Context, reader taskreadiness.PassiveTaskReader, watch *Report) (int, *ReadFault) {
	ready := 0
	for index, prior := range watch.Tasks {
		facts, observed, err := taskreadiness.ReadPassiveTaskObservation(ctx, reader, prior.TaskID)
		if taskretirement.PrunedOnly(err) {
			return 0, &ReadFault{TaskID: prior.TaskID, Code: "task_pruned", Err: tasktarget.ReadError(prior.TaskID, err)}
		}
		if err != nil {
			return 0, &ReadFault{TaskID: prior.TaskID, Code: "task_observation_failed", Err: err}
		}
		if !facts.Exists {
			return 0, &ReadFault{TaskID: prior.TaskID, Code: "task_not_found", Err: targetabsence.MissingTask(prior.TaskID, os.ErrNotExist)}
		}
		item := Item{TaskID: prior.TaskID, Admission: observed.Admission.String(), Liveness: observed.Liveness.String(), Publication: observed.Publication.String(), Ready: observed.Ready, Readiness: observed.Readiness, Status: observed.Status}
		if observed.FailureCode != "" {
			item.Failure = &failureview.Failure{Code: observed.FailureCode, Stage: "wait", NextAction: "inspect_task"}
		}
		if record := observed.OperatorDisposition; record != nil {
			item.Settlement = settlementview.Task(record.Challenge, record)
			item.Failure.NextAction = "stop_and_report"
		}
		watch.Tasks[index] = item
		if observed.Ready {
			ready++
		}
	}
	return ready, nil
}

func (watch *Report) AdministrativelySettled() bool {
	settledCount := 0
	for _, item := range watch.Tasks {
		if item.Settlement != nil {
			settledCount++
		}
	}
	return settledCount > 0 && (watch.Mode == "all" || settledCount == len(watch.Tasks))
}
