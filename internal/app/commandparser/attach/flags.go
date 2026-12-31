// Package attach binds the flags of the command that watches one task.
package attach

import (
	"errors"
	"flag"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func Spec[P any](register func(*flag.FlagSet, *P) error) command.Spec[P] {
	return command.Spec[P]{
		Name: "attach", Summary: "Watch one local task live as a stream of JSON records", Operands: "TASK_ID", Register: register,
		Notes: "\nRequired: --json. Without --input, attach only reads. It never collects a result or stops a task. " +
			"With --input, each line of standard input is one JSON message for the task, and attach writes one submission record for it. " +
			"A reply has kind, id, request_id and answers; a steer has kind, id and text; author is optional. " +
			"The end of the input does not end the watch. " +
			"It starts near the end of the output and names how much it left out. " +
			"To continue after a break, pass the cursor of the last record you handled to --after.\n",
		ExitNotes: "  0 the task ended; its last record says how.\n" +
			"  1 the watch stopped before the task ended; the error record says why and holds a cursor to continue with.\n" +
			"  2 the request is invalid; with --input also when standard input is a terminal or another device.\n" +
			"  3 the output is saved but its result was never published; run delegate collect, then attach again.\n" +
			"  4 the published result is rejected.\n",
		Example: []string{"delegate", "attach", "TASK_ID", "--json"},
	}
}

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	fs.StringVar(&a.Root, "root", "", "Advanced explicit state root `ABS`; omit for the configured default")
	fs.BoolVar(&a.JSON, "json", false, "emit one versioned JSON record per line (required)")
	fs.BoolVar(&a.AttachAll, "all-output", false, "start with the first output instead of the last 64 KiB")
	fs.BoolVar(&a.AttachNative, "native", false, "also send stdout and stderr exactly as the provider wrote them")
	fs.BoolVar(&a.AttachInput, "input", false, "send the messages on standard input to the task, one JSON object per line")
	fs.Func("after", "continue after the record with this `CURSOR`", func(value string) error {
		if value == "" {
			return errors.New("the CURSOR is empty; leave the flag out to start a new watch")
		}
		a.AttachAfter = value
		return nil
	})
}

func Validate(a *commandinput.Values, positional []string) error {
	if a.Root != "" && !filepath.IsAbs(a.Root) {
		return errors.New("attach --root must be absolute")
	}
	if len(positional) != 1 {
		return errors.New("attach requires exactly one TASK_ID")
	}
	a.TaskID = positional[0]
	if strings.HasPrefix(a.TaskID, "remote:") {
		return errors.New("attach watches local tasks only; run it on the machine that runs the task, with that machine's task ID")
	}
	if err := recordid.ValidateTaskID(a.TaskID); err != nil {
		return err
	}
	if !a.JSON {
		return errors.New("attach requires --json")
	}
	if a.AttachAfter != "" && a.AttachAll {
		return errors.New("attach accepts either --after or --all-output")
	}
	return nil
}
