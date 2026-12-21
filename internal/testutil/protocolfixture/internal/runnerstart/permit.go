package runnerstart

import (
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	injection "github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/claimfailure"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/cleanup"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/eventlog"
)

type Options struct {
	ID, Budget, Sink string
	PID              int
	Checkpoint       *injection.Injector
}

func Consume(td *taskdir.TaskDir, permit *taskdir.StartPermit, o *Options) int {
	if err := permit.Consume(); err != nil {
		return claimfailure.Exit(err, task.ErrAlreadyStarted, 11)
	}
	if err := o.Checkpoint.Point("after-start-consume"); err != nil {
		return claimfailure.Exit(err, task.ErrAlreadyStarted, 11)
	}
	if err := eventlog.Record(o.Sink, "runner_sink", o.ID); err != nil {
		return claimfailure.Exit(err, task.ErrAlreadyStarted, 11)
	}
	if err := o.Checkpoint.Point("after-start-sink"); err != nil {
		return claimfailure.Exit(err, task.ErrAlreadyStarted, 11)
	}
	pid := o.PID
	if pid == 0 {
		pid = os.Getpid()
	}
	if err := td.RecordStarted(int64(pid)); err != nil {
		return claimfailure.Exit(err, task.ErrAlreadyStarted, 11)
	}
	return 0
}

func Prepare(cleanupResult *cleanup.Result, td *taskdir.TaskDir, o *Options) (*taskdir.StartPermit, int) {
	var nanos int64
	if o.Budget != "" {
		budget, err := policy.ParseExecutionBudget(o.Budget)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return nil, 2
		}
		// PrepareStart reads zero nanoseconds as "no assertion", so an exact
		// unlimited assertion cannot be expressed; refuse it rather than
		// silently skipping the check.
		if _, finite := budget.Finite(); !finite {
			fmt.Fprintln(os.Stderr, "claim -budget asserts an exact finite budget; unlimited cannot be asserted")
			return nil, 2
		}
		nanos = budget.Nanos()
	}
	permit, err := td.PrepareStart(nanos)
	if err != nil {
		return nil, claimfailure.Exit(err, task.ErrAlreadyStarted, 11)
	}
	if err = o.Checkpoint.Event("start-permit-issued", o.ID); err != nil {
		cleanupResult.Report(permit.Release())
		return nil, 1
	}
	if err = o.Checkpoint.Point("before-start-consume"); err != nil {
		cleanupResult.Report(permit.Release())
		return nil, 1
	}
	return permit, 0
}
