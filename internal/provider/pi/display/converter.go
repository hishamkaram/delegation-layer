// Package display shows what Pi prints while it works in the common form. It
// never decides a task's result; that belongs to the stream and interaction
// packages.
package display

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	pievent "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/event"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// ForTask returns Pi's converter. JSON and RPC mode print the same events; RPC
// mode adds records of its own, which JSON mode never prints.
func ForTask(taskspec.TaskRecord) display.Converter {
	return display.Converter{Revision: "pi-1", Convert: event}
}

type converter func(line providerjson.Value, emit display.Emit) error

func event(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("type")
	if err != nil {
		return err
	}
	name, err := field.Required(fields, line, "type")
	if err != nil {
		return err
	}
	kind, _, err := display.Head(name, display.MaxNameBytes)
	if err != nil {
		return err
	}
	convert, known := events[kind]
	if !known {
		return display.EmitUnknown(kind, emit)
	}
	return convert(line, emit)
}

// Pi writes text in pieces that do not say which message they belong to, so
// only the finished message is shown.
var events = map[string]converter{
	pievent.MessageEnd:       message,
	"tool_execution_start":   toolStart,
	"tool_execution_end":     toolEnd,
	pievent.AutoRetryStart:   notice(display.Warning, "errorMessage"),
	pievent.AutoRetryEnd:     retryEnd,
	pievent.CompactionStart:  compactionStart,
	pievent.CompactionEnd:    compactionEnd,
	pievent.ExtensionRequest: extensionRequest,
	"extension_error":        notice(display.Warning, "error"),
	pievent.Response:         response,
	pievent.Error:            notice(display.Error, "error"),
	// These have nothing to show that the others do not.
	pievent.Session: nativeOnly, pievent.AgentStart: nativeOnly, pievent.AgentEnd: nativeOnly, pievent.AgentSettled: nativeOnly,
	pievent.TurnStart: nativeOnly, pievent.TurnEnd: nativeOnly, pievent.MessageStart: nativeOnly, pievent.MessageUpdate: nativeOnly,
	"tool_execution_update": nativeOnly, "bash_execution_update": nativeOnly,
	pievent.QueueUpdate: nativeOnly, "entry_appended": nativeOnly, "session_info_changed": nativeOnly, "thinking_level_changed": nativeOnly,
	"summarization_retry_scheduled": nativeOnly, "summarization_retry_attempt_start": nativeOnly, "summarization_retry_finished": nativeOnly,
}

func nativeOnly(providerjson.Value, display.Emit) error { return nil }

func notice(level display.Level, name string) converter {
	return func(line providerjson.Value, emit display.Emit) error {
		fields, err := line.Object(name)
		if err != nil {
			return err
		}
		return field.Notice(level, fields, line, name, emit)
	}
}

// response shows why Pi refused a command. What it accepted, the task's journal
// already shows.
func response(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("success", "error")
	if err != nil {
		return err
	}
	succeeded, err := truth(fields, line, "success")
	if err != nil || succeeded {
		return err
	}
	return field.Notice(display.Error, fields, line, "error", emit)
}

func retryEnd(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("success", "finalError")
	if err != nil {
		return err
	}
	if succeeded, err := truth(fields, line, "success"); err != nil || succeeded {
		return err
	}
	if _, explained := field.Present(fields, "finalError"); !explained {
		return nil
	}
	return field.Notice(display.Error, fields, line, "finalError", emit)
}
