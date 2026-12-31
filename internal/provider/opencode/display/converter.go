// Package display shows what OpenCode prints while it works in the common form.
// It never decides a task's result; that belongs to the acp and runstream
// packages.
package display

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// ForTask returns the converter for any OpenCode task. A task runs over ACP, or
// opencode run printed it before Delegate used ACP; each line says which.
func ForTask(taskspec.TaskRecord) display.Converter {
	return display.Converter{Revision: "opencode-1", Convert: convert}
}

func convert(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("type", "part", "error", "method", "params")
	if err != nil {
		return err
	}
	if _, run := fields["type"]; run {
		return event(line, fields, emit)
	}
	return frames.Convert(line, fields, emit)
}
