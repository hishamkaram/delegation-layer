// Package watch follows one local task for a program or a person. Both get the
// same records, the same way to send a message and the same failures.
package watch

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/attachcommand/pinned"
	"github.com/hishamkaram/delegation-layer/internal/app/attachcommand/submitter"
	"github.com/hishamkaram/delegation-layer/internal/app/attachcommand/unsenttext"
	"github.com/hishamkaram/delegation-layer/internal/app/storeaccess"
	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"
	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/cursor"
	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/targetabsence"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

const (
	exitFailed          = 1
	exitInvalidRequest  = 2
	exitCollectRequired = 3
)

// Task names one local task. An empty Root is the configured default.
type Task struct {
	Root, ID string
	Catalog  provider.Catalog
	Registry predicate.Registry
}

// Opening is what a person may do with the watched task. Submit acts on the
// watched root and stays usable after the watch.
type Opening struct {
	Submit attach.Submit
	// Unsent is where the window keeps what it has not sent. Recover is usable only
	// while the watch opens.
	Unsent unsent.Folder
}

// Run sends the records of the task until it ends and returns the exit status.
// Beside an error it returns the cursor to continue with. opened may be nil. It
// is called before the first record.
func (t Task) Run(ctx context.Context, options attach.Options, opened func(Opening), emit attach.Emit) (exit int, after string, resultErr error) {
	root, err := statepath.ResolveRoot(t.Root)
	if err != nil {
		return exitFailed, "", taskread.Classify("root", err)
	}
	store, err := storeaccess.ReadRemote(ctx, root, t.Registry, nil)
	if err != nil {
		return exitFailed, "", taskread.Classify("root", err)
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	if options.Input != nil || opened != nil {
		pin, pinErr := store.PinRootContext(ctx)
		if pinErr != nil {
			return exitFailed, "", taskread.Classify("root", pinErr)
		}
		target := pinned.Task{Root: root, Registry: t.Registry, Pin: pin, ID: t.ID}
		submit := submitter.Submitter{Task: target}.Submit
		if options.Input != nil {
			options.Submit = submit
		}
		if opened != nil {
			opened(Opening{Submit: submit, Unsent: unsenttext.Folder{Task: target, Store: store}})
		}
	}
	exit, after, err = attach.Run(ctx, store, t.Catalog, t.ID, options, emit)
	return exit, after, tasktarget.ReadError(t.ID, err)
}

// Describe turns a stopped watch of task id into its public failure and exit status.
func Describe(id string, err error) (*record.Error, int) {
	var stopped *attach.StoppedError
	var unsupported *input.UnsupportedError
	stage := "task"
	if broken := (*input.ReadError)(nil); errors.As(err, &broken) {
		stage = "input"
	}
	if refused := (*attach.EmitError)(nil); errors.As(err, &refused) {
		stage = "output"
	}
	switch {
	case errors.As(err, &unsupported):
		return &record.Error{Code: string(taskread.InvalidRequest), ReasonCode: "input_unsupported", Stage: "input", NextAction: "correct_request", Message: err.Error()}, exitInvalidRequest
	case errors.Is(err, cursor.ErrInvalid):
		return &record.Error{Code: string(taskread.InvalidCursor), Stage: "task", NextAction: "attach_without_after", Message: err.Error()}, exitInvalidRequest
	case errors.As(err, &stopped) && stopped.CollectRequired:
		return &record.Error{Code: record.CollectRequired, Stage: "task", NextAction: "collect_task", Message: err.Error()}, exitCollectRequired
	case errors.As(err, &stopped):
		return &record.Error{Code: "task_state_unknown", ReasonCode: string(stopped.State.Reason), Stage: "task", NextAction: "inspect_task", Message: err.Error()}, exitFailed
	}
	known := taskread.Classify(stage, err)
	failure := &record.Error{Code: string(known.Code), ReasonCode: known.ReasonCode, Stage: known.Stage, NextAction: known.NextAction, Message: err.Error()}
	if known.Code == taskread.TaskNotFound {
		failure.NextAction, failure.Message = "check_task_id", targetabsence.MissingTask(id, err).Error()
	}
	return failure, exitFailed
}
