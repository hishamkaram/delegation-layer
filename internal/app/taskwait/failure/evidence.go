package failure

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/taskwait"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootrefusal"
)

func Project(response controlresponse.Envelope, code string, err error) (controlresponse.Envelope, int, error) {
	response.Failure = &failureview.Failure{Code: code, Stage: "wait", NextAction: "stop_and_report"}
	if code == "task_pruned" {
		// Retention consumed the ID and removed its records; nothing retries.
		response.Failure.NextAction = "none"
	}
	if refused := rootrefusal.Of(err); refused != nil {
		// No task was read: the refused state root is the whole cause.
		response.Failure.ReasonCode = refused.ReasonCode
	} else if code == "task_observation_failed" {
		err = waitEvidenceError{cause: err}
	}
	return commandfailure.Result(response, err, 1)
}

// Keep arbitrary storage/interpreter diagnostics out of control responses while
// preserving typed causes for callers and cleanup retention.
type waitEvidenceError struct{ cause error }

func (waitEvidenceError) Error() string {
	return "Delegate could not validate task evidence; inspect the task records."
}

func (e waitEvidenceError) Unwrap() error { return e.cause }

// A finite watch expiring cannot erase an independently observed evidence or
// cleanup fault. Only a whole deadline error is the pending exit convention.
func Round(ctx context.Context, watch time.Duration, response controlresponse.Envelope, fault *taskwait.ReadFault) (controlresponse.Envelope, int, error) {
	if watch > 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) && prooferr.AllErrorCauses(fault.Err, func(leaf error) bool { return errors.Is(leaf, context.DeadlineExceeded) }) {
		return response, 3, nil
	}
	// A failed round reports no task summaries: their placeholders were never
	// observed, and an absent or pruned task must not read as pending. This is
	// the same shape as task_not_found for a missing root.
	response.TaskID, response.Wait = fault.TaskID, nil
	return Project(response, fault.Code, fault.Err)
}
