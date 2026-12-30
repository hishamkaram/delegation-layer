// Package display shows what Codex prints while it works in the common form.
// It never decides a task's result; that belongs to the stream and interaction
// packages.
package display

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// ForTask returns the converter for the format that the task asked Codex for.
// An interactive task runs the app server; every other task, a review included,
// prints the events of codex exec.
func ForTask(record taskspec.TaskRecord) display.Converter {
	if record.RequestedConfig.Interactive {
		return display.Converter{Revision: "codex-app-server-1", Convert: notification}
	}
	return display.Converter{Revision: "codex-exec-1", Convert: event}
}
