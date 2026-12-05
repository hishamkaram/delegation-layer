package app

import (
	"context"
	"errors"
	"flag"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

type TaskReadArguments struct {
	Operation      string
	Request        taskread.Request
	DescriptorFile string
}

func configureReadPath(a *Arguments, path []string) {
	switch a.Command {
	case "filesystem":
		a.Filesystem.Operation = path[1]
	case "task-read":
		a.TaskRead.Operation = path[1]
	case "native-read":
		a.NativeRead.Operation = path[1]
	}
}

func validateReadArguments(a *Arguments, fs *flag.FlagSet) error {
	if a.Root == "" {
		return errors.New("native reads require explicit --root ABS")
	}
	if a.Command == "task-read" {
		return validateTaskReadArguments(a, fs)
	}
	return validateNativeReadArguments(*a, fs.Args())
}

func runNativeReadContext(ctx context.Context, a Arguments, deps Dependencies) commandResult {
	if a.Command == "task-read" {
		return taskReadCommandContext(ctx, a, deps)
	}
	return nativeReadCommandContext(ctx, a, deps)
}

func taskReadSpec() commandSpec {
	return withFlags(commandSpec{Name: "task-read", Summary: "Read Native local task evidence without mutation authority", Children: []commandSpec{
		leaf("list", "Read one bounded local task history page", ""),
		leaf("show", "Read immutable task request and effective configuration", "TASK_ID"),
		leaf("status", "Observe current task facts without repair or process controls", "TASK_ID"),
		leaf("events", "Read bounded existing interaction events", "TASK_ID"),
		leaf("logs", "Read descriptors or exact log bytes", "TASK_ID"),
		leaf("result", "Read verified committed result bytes", "TASK_ID"),
	}}, registerTaskReadFlags)
}

func registerTaskReadFlags(fs *flag.FlagSet, a *Arguments) {
	r := &a.TaskRead.Request
	fs.StringVar(&a.Root, "root", "", "selected absolute Native state root")
	fs.BoolVar(&a.JSON, "json", false, "emit versioned JSON")
	fs.StringVar(&r.ExpectedRoot, "expected-root", "", "expected selected Native root guard")
	fs.DurationVar(&a.Connector.ControlTimeout, "control-timeout", defaultConnectorControlTimeout, "finite Native read deadline")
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

func validateTaskReadArguments(a *Arguments, fs *flag.FlagSet) error {
	r := &a.TaskRead.Request
	r.Operation = taskread.Operation(a.TaskRead.Operation)
	if r.Operation == taskread.List {
		if err := validateNoPositional("task-read list", fs.Args()); err != nil {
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
	if err := a.validatePaths(); err != nil {
		return err
	}
	if a.Connector.ControlTimeout <= 0 || a.Connector.ControlTimeout > defaultConnectorControlTimeout {
		return errors.New("task-read control timeout must be positive and at most 30s")
	}
	if r.Limit <= 0 && (r.Operation == taskread.List || r.Operation == taskread.Logs || r.Operation == taskread.Result) {
		return errors.New("read limit must be positive")
	}
	return validateTaskReadDescriptor(*a)
}

func validateTaskReadDescriptor(a Arguments) error {
	r := a.TaskRead.Request
	if r.Operation == taskread.Result {
		path := a.TaskRead.DescriptorFile
		if path == "" || (path != "-" && !filepath.IsAbs(path)) {
			return errors.New("task-read result requires --expected-descriptor ABS or -")
		}
		// The strict descriptor is read at the I/O edge. Validate the remaining
		// request with a valid value; this does not assert publication authority.
		copy := r
		copy.Descriptor = &task.PayloadDescriptor{Basename: "result.txt", Length: 1, SHA256: task.ComputeSHA256([]byte("x"))}
		return taskread.Validate(copy)
	}
	return taskread.Validate(r)
}

func taskReadCommandContext(ctx context.Context, a Arguments, deps Dependencies) (result commandResult) {
	response := newResponse("task-read")
	ctx, cancel := context.WithTimeout(ctx, a.Connector.ControlTimeout)
	defer cancel()
	request := a.TaskRead.Request
	if request.Operation == taskread.Result {
		var descriptor task.PayloadDescriptor
		if err := readConnectorJSON(ctx, a.TaskRead.DescriptorFile, deps.Input, &descriptor); err != nil {
			return nativeReadFailure(response, taskread.Failure(taskread.InvalidRequest, "descriptor", err))
		}
		request.Descriptor = &descriptor
	}
	root, err := tasklifecycle.ResolveRoot(a.Root)
	if err != nil {
		return nativeReadFailure(response, taskread.Classify("root", err))
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, deps.storeDependencies().registry())
	if err != nil {
		return nativeReadFailure(response, taskread.Classify("root", err))
	}
	defer func() { closeNativeReadResult(&result, reader.Close) }()
	response.RootID, response.TaskID = reader.RootID(), request.TaskID
	read := taskread.Reader{Store: reader, Queue: currentTaskQueue(root, deps), Catalog: deps.Catalog, Registry: deps.storeDependencies().registry(), Environment: deps.Environment}
	value, observation, err := read.Read(ctx, request)
	if value.Version != 0 {
		response.TaskRead = &value
	}
	response.TaskObservation = observation
	applyCurrentTaskResponse(&response, observation)
	if err != nil {
		return nativeReadFailure(response, err)
	}
	return commandResult{response: response}
}

func currentTaskQueue(root string, deps Dependencies) tasklifecycle.NativeCurrentQueue {
	lookup := deps.supervisorLookup()
	return tasklifecycle.NativeCurrentQueue{Root: root, Options: deps.supervisorControlScope(), SelectPair: func(context.Context) (string, string, error) {
		return installation.ResolvePrivateSupervisorExecutables(lookup)
	}}
}

func applyCurrentTaskResponse(response *Response, observed *tasklifecycle.CurrentTaskObservation) {
	if observed == nil {
		return
	}
	response.Admission, response.Liveness, response.Publication = observed.Admission, observed.Liveness, observed.Publication
	response.Status, response.Outcome, response.EvidenceSHA256 = observed.Status, observed.Outcome, observed.EvidenceSHA256
}

func nativeReadFailure(response Response, err error) commandResult {
	failure := taskread.Classify("observe", err)
	response.Failure = &DispatchFailureResponse{Code: string(failure.Code), ReasonCode: failure.ReasonCode, Stage: failure.Stage, NextAction: failure.NextAction}
	return failed(response, failure, 1)
}

func closeNativeReadResult(result *commandResult, closeOperation func() error) {
	if err := closeOperation(); err != nil {
		clearNativeReadPayload(&result.response)
		failure := taskread.Classify("close", err)
		mergeCommandClose(result, func() error { return failure })
		result.response.Failure = &DispatchFailureResponse{Code: string(failure.Code), ReasonCode: failure.ReasonCode, Stage: failure.Stage, NextAction: failure.NextAction}
	}
}
