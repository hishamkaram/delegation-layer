// Package display shows what Claude prints while it works in the common form.
// It never decides a task's result; that belongs to the stream package.
package display

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// ForTask returns the converter for a task's output. Claude prints the same
// events with and without --interactive.
func ForTask(taskspec.TaskRecord) display.Converter {
	return display.Converter{Revision: "claude-stream-json-1", Convert: event}
}

// event converts one line. Claude prints a message block whole, never in
// pieces. Every other event is about the session, not the agent's work; it
// stays available as native output.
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
	switch kind {
	case "assistant":
		return assistant(line, emit)
	case "user":
		return toolResults(line, emit)
	case "system":
		return information(line, emit)
	case "result":
		return failures(line, emit)
	default:
		return nil
	}
}

// information shows what Claude tells its user about the run, for example that
// a hook refused a message.
func information(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("subtype", "level", "content")
	if err != nil {
		return err
	}
	subtype, _, err := field.Text(fields, "subtype", display.MaxNameBytes)
	if err != nil || subtype != "informational" {
		return err
	}
	reported, _, err := field.Text(fields, "level", display.MaxNameBytes)
	if err != nil {
		return err
	}
	level := display.Level(reported)
	if level != display.Warning && level != display.Error {
		return nil
	}
	content, err := field.Required(fields, line, "content")
	if err != nil {
		return err
	}
	return display.EmitNotice(level, content, emit)
}

// failures shows why a turn failed. The answer itself was already shown as the
// agent's text.
func failures(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("errors")
	if err != nil {
		return err
	}
	reported, failed := field.Present(fields, "errors")
	if !failed {
		return nil
	}
	return reported.Array(func(failure providerjson.Value) error {
		return display.EmitNotice(display.Error, failure, emit)
	})
}
