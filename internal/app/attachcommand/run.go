// Package attachcommand connects the attach command to the task store and to
// standard output.
package attachcommand

import (
	"context"
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	"github.com/hishamkaram/delegation-layer/internal/app/storeaccess"
	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"
	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/cursor"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

const (
	exitFailed          = 1
	exitInvalidRequest  = 2
	exitCollectRequired = 3
)

// output remembers a failed write, after which nothing more can be reported.
type output struct {
	writer io.Writer
	failed error
}

func (o *output) emit(sent record.Record) error {
	line, err := sent.Encode()
	if err != nil {
		return err
	}
	_, o.failed = o.writer.Write(line)
	return o.failed
}

// Run watches one task and writes its records until the task ends.
func Run(ctx context.Context, a commandinput.Values, catalog provider.Catalog, registry predicate.Registry, stdout, stderr io.Writer) int {
	out := &output{writer: stdout}
	exit, after, err := watch(ctx, a, catalog, registry, out)
	if err == nil {
		return exit
	}
	if out.failed != nil {
		return commandoutput.CLIError(stderr, err, exitFailed)
	}
	failure, exit := describe(err)
	if err = out.emit(record.Record{Type: record.TypeError, TaskID: a.TaskID, Cursor: after, Error: failure}); err != nil {
		return commandoutput.CLIError(stderr, err, exitFailed)
	}
	return exit
}

func watch(ctx context.Context, a commandinput.Values, catalog provider.Catalog, registry predicate.Registry, out *output) (exit int, after string, resultErr error) {
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return exitFailed, "", taskread.Classify("root", err)
	}
	store, err := storeaccess.ReadRemote(ctx, root, registry, nil)
	if err != nil {
		return exitFailed, "", taskread.Classify("root", err)
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	exit, after, err = attach.Run(ctx, store, catalog, a.TaskID, attach.Options{All: a.AttachAll, Native: a.AttachNative, After: a.AttachAfter}, out.emit)
	return exit, after, tasktarget.ReadError(a.TaskID, err)
}

// describe turns a stopped watch into its public failure and exit status.
func describe(err error) (*record.Error, int) {
	var stopped *attach.StoppedError
	switch {
	case errors.Is(err, cursor.ErrInvalid):
		return &record.Error{Code: string(taskread.InvalidCursor), Stage: "task", NextAction: "attach_without_after", Message: err.Error()}, exitInvalidRequest
	case errors.As(err, &stopped) && stopped.CollectRequired:
		return &record.Error{Code: "collect_required", Stage: "task", NextAction: "collect_task", Message: err.Error()}, exitCollectRequired
	case errors.As(err, &stopped):
		return &record.Error{Code: "task_state_unknown", ReasonCode: string(stopped.State.Reason), Stage: "task", NextAction: "inspect_task", Message: err.Error()}, exitFailed
	}
	known := taskread.Classify("task", err)
	return &record.Error{Code: string(known.Code), ReasonCode: known.ReasonCode, Stage: known.Stage, NextAction: known.NextAction, Message: err.Error()}, exitFailed
}
