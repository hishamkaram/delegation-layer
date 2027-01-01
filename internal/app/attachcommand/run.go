// Package attachcommand writes the records of one task for a program.
package attachcommand

import (
	"context"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/attachcommand/watch"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider"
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
func Run(ctx context.Context, a commandinput.Values, catalog provider.Catalog, registry predicate.Registry, stdin io.Reader, stdout, stderr io.Writer) int {
	out := &output{writer: stdout}
	exit, after, err := follow(ctx, a, watch.Task{Root: a.Root, ID: a.TaskID, Catalog: catalog, Registry: registry}, stdin, out)
	if err == nil {
		return exit
	}
	if out.failed != nil {
		return commandoutput.CLIError(stderr, err, 1)
	}
	failure, exit := watch.Describe(a.TaskID, err)
	if err = out.emit(record.Record{Type: record.TypeError, TaskID: a.TaskID, Cursor: after, Error: failure}); err != nil {
		return commandoutput.CLIError(stderr, err, 1)
	}
	return exit
}

func follow(ctx context.Context, a commandinput.Values, task watch.Task, stdin io.Reader, out *output) (int, string, error) {
	options := attach.Options{All: a.AttachAll, Native: a.AttachNative, After: a.AttachAfter}
	if a.AttachInput {
		var err error
		if options.Input, err = input.NewReader(stdin); err != nil {
			return 0, "", err
		}
	}
	return task.Run(ctx, options, nil, out.emit)
}
