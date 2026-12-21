package watch

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/taskwait"
	waitfailure "github.com/hishamkaram/delegation-layer/internal/app/taskwait/failure"
	taskreadiness "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/readiness"
)

// Each round reads every requested task, including after one becomes ready,
// so any-of includes all finished tasks observed in that round. One deadline
// bounds all rounds and reads; there is no per-task renewal.
func Run(ctx context.Context, a commandinput.Values, reader taskreadiness.PassiveTaskReader, response controlresponse.Envelope, poll time.Duration) (controlresponse.Envelope, int, error) {
	watch := taskwait.New(a.WaitAll, len(a.WaitTaskIDs))
	response.Wait = watch
	deadline := time.Now().Add(a.Watch)
	readCtx := ctx
	cancel := func() {}
	if a.Watch > 0 {
		readCtx, cancel = context.WithDeadline(ctx, deadline)
	}
	defer cancel()

	for _, id := range a.WaitTaskIDs {
		watch.Tasks = append(watch.Tasks, taskwait.Pending(id))
	}
	for {
		fault := watch.ReadRound(readCtx, reader)
		if fault != nil {
			return waitfailure.Round(readCtx, a.Watch, response, fault)
		}

		if watch.Satisfied {
			return response, 0, nil
		}
		if watch.AdministrativelySettled() {
			response.Failure = &failureview.Failure{Code: "administrative_settlement", Stage: "wait", NextAction: "stop_and_report"}
			return response, 1, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return response, 3, nil
		}
		if err := awaitWaitPoll(readCtx, deadline, poll); err != nil {
			if errors.Is(err, context.Canceled) {
				return waitfailure.Project(response, "task_observation_failed", err)
			}
			return response, 3, nil
		}
	}
}

// Poll timing owns its timer independently from evidence classification.
func awaitWaitPoll(ctx context.Context, deadline time.Time, poll time.Duration) error {
	timer := time.NewTimer(min(poll, time.Until(deadline)))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
