// Package display shows what Antigravity prints in the common form. It never
// decides a task's result; that belongs to the acp and printstream packages.
package display

import (
	acpdisplay "github.com/hishamkaram/delegation-layer/internal/provider/acp/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// frames is how Antigravity uses ACP.
var frames = acpdisplay.Dialect{Failure: failedRequest, ExitCode: commandExitCode}

// ForTask returns the converter for any Antigravity task. An interactive task
// runs over ACP, and an ordinary one prints one object at its end; each line says
// which it is.
func ForTask(taskspec.TaskRecord) display.Converter {
	return display.Converter{Revision: "antigravity-1", Convert: convert}
}

func convert(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("jsonrpc", "error", "method", "params", "response", "status")
	if err != nil {
		return err
	}
	if _, acp := fields["jsonrpc"]; acp {
		return frames.Convert(line, fields, emit)
	}
	return printed(line, fields, emit)
}

// printed shows the object that agy --print writes when it ends. A failed run
// can hold the text written before the failure as well.
func printed(line providerjson.Value, fields map[string]providerjson.Value, emit display.Emit) error {
	if _, err := field.Required(fields, line, "status"); err != nil {
		return err
	}
	response, err := field.Required(fields, line, "response")
	if err != nil {
		return err
	}
	if response.End-response.Start > int64(len(`""`)) {
		if err = display.EmitText(response, "response", display.Replace, emit); err != nil {
			return err
		}
	}
	if failure, failed := field.Present(fields, "error"); failed {
		return display.EmitNotice(display.Error, failure, emit)
	}
	return nil
}

func failedRequest(failure providerjson.Value, emit display.Emit) error {
	fields, err := failure.Object("message")
	if err != nil {
		return err
	}
	return field.Notice(display.Error, fields, failure, "message", emit)
}

func commandExitCode(fields map[string]providerjson.Value) (*int, error) {
	return field.ExitCode(fields, "exit_code", "rawOutput")
}
