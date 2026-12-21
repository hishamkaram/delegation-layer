package schedulerloop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/pulse"
	schedulerruntime "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime"
	schedulenotify "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/notification"
	scheduleprojection "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/projection"
)

type Tasks interface {
	schedulerruntime.Tasks
	scheduleprojection.Reader
}

func Execute(ctx context.Context, schedules contract.Store, resident bool, acquire func() Tasks, hooks schedulenotify.HookRunner, stderr io.Writer) (resultErr error) {
	wakes, err := pulse.New()
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, wakes.Close()) }()
	wakes.Start()
	tasks := acquire()
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var reportMu sync.Mutex
	var reportErr error
	err = schedulerruntime.Run(runCtx, schedulerruntime.Config{
		Store: schedules, Tasks: tasks, Waker: wakes, Evidence: tasks, Hooks: hooks,
		Report: func(event schedulerruntime.Event) {
			reportMu.Lock()
			defer reportMu.Unlock()
			if reportErr != nil {
				return
			}
			_, reportErr = fmt.Fprintf(stderr, "scheduler phase=%s schedule_id=%s task_id=%s code=%s stage=%s next_action=%s\n", event.Phase, event.ScheduleID, event.TaskID, event.Code, event.Stage, event.NextAction)
			if reportErr != nil {
				cancel()
			}
		},
	})
	err = errors.Join(err, reportErr)
	return schedulerRuntimeError(err, resident)
}
