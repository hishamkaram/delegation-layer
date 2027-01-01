package taskquery

import (
	"errors"
	"flag"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

func Spec[P any](register func(*flag.FlagSet, *P) error) command.Spec[P] {
	leaf := command.Leaf[P]
	return command.Spec[P]{Register: register, Name: "task-read", Summary: "Read Native local task evidence without mutation authority", Children: []command.Spec[P]{
		leaf("list", "Read one bounded local task history page", ""),
		leaf("show", "Read immutable task request and effective configuration", "TASK_ID"),
		leaf("status", "Observe current task facts without repair or process controls", "TASK_ID"),
		leaf("events", "Read bounded existing interaction events", "TASK_ID"),
		leaf("logs", "Read descriptors or exact log bytes", "TASK_ID"),
		leaf("result", "Read verified committed result bytes", "TASK_ID"),
	}}
}

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	r := &a.TaskRead.Request
	fs.StringVar(&a.Root, "root", "", "selected absolute Native state root")
	fs.BoolVar(&a.JSON, "json", false, "emit versioned JSON")
	fs.StringVar(&r.ExpectedRoot, "expected-root", "", "expected selected Native root guard")
	fs.DurationVar(&a.Connector.ControlTimeout, "control-timeout", commandinput.DefaultConnectorControlTimeout, "finite Native read deadline")
	switch taskread.Operation(a.TaskRead.Operation) {
	case taskread.List:
		fs.StringVar(&r.Cursor, "cursor", "", "exclusive history cursor")
		fs.IntVar(&r.Limit, "limit", 50, "task rows per page (1..200)")
		fs.StringVar(&r.Search, "search", "", "bounded metadata text filter")
		fs.StringVar(&r.Admission, "admission", "", "last observed admission filter")
		fs.StringVar(&r.Liveness, "liveness", "", "last observed liveness filter")
		fs.StringVar(&r.Publication, "publication", "", "last observed publication filter")
		fs.StringVar(&r.Status, "status", "", "last observed task status filter")
	case taskread.Show, taskread.Status:
	case taskread.Events:
		fs.Uint64Var(&r.After, "after", 0, "last returned interaction event sequence")
	case taskread.Logs:
		fs.StringVar(&r.Stream, "stream", "", "stdout or stderr; omit to read descriptors")
		fs.StringVar(&r.Cursor, "cursor", "", "prior log object and offset cursor")
		fs.Int64Var(&r.Offset, "offset", 0, "zero-based log byte offset")
		fs.IntVar(&r.Limit, "limit", 65536, "maximum decoded bytes (1..65536)")
	case taskread.Result:
		fs.StringVar(&a.TaskRead.DescriptorFile, "expected-descriptor", "", "exact committed descriptor JSON file or - for stdin")
		fs.Int64Var(&r.Offset, "offset", 0, "zero-based result byte offset")
		fs.IntVar(&r.Limit, "limit", 65536, "maximum decoded bytes (1..65536)")
	}
}

func Validate(a *commandinput.Values, fs *flag.FlagSet) error {
	r := &a.TaskRead.Request
	r.Operation = taskread.Operation(a.TaskRead.Operation)
	if r.Operation == taskread.List {
		if err := command.NoPositional("task-read list", fs.Args()); err != nil {
			return err
		}
	} else {
		if len(fs.Args()) != 1 {
			return errors.New("task-read requires exactly one local task ID")
		}
		r.TaskID = fs.Args()[0]
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "offset" {
			r.OffsetSet = true
		}
	})
	if err := a.ValidatePaths(); err != nil {
		return err
	}
	if a.Connector.ControlTimeout <= 0 || a.Connector.ControlTimeout > commandinput.DefaultConnectorControlTimeout {
		return errors.New("task-read control timeout must be positive and at most 30s")
	}
	if r.Limit <= 0 && (r.Operation == taskread.List || r.Operation == taskread.Logs || r.Operation == taskread.Result) {
		return errors.New("read limit must be positive")
	}
	return validateTaskReadDescriptor(*a)
}

func validateTaskReadDescriptor(a commandinput.Values) error {
	r := a.TaskRead.Request
	if err := command.SHA256("--expected-root", r.ExpectedRoot); err != nil {
		return err
	}
	if r.Operation == taskread.Result {
		path := a.TaskRead.DescriptorFile
		if path == "" || (path != "-" && !filepath.IsAbs(path)) {
			return errors.New("task-read result requires --expected-descriptor ABS or -")
		}
		// The strict descriptor is read at the I/O edge. Validate the remaining
		// request with a valid value; this does not assert publication authority.
		copy := r
		copy.Descriptor = &taskpayload.PayloadDescriptor{Basename: "result.txt", Length: 1, SHA256: taskdigest.ComputeSHA256([]byte("x"))}
		return taskread.Validate(copy)
	}
	return taskread.Validate(r)
}
