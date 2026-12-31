package display

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

func notice(level display.Level, fields map[string]providerjson.Value, parent providerjson.Value, name string, emit display.Emit) error {
	message, err := field.Required(fields, parent, name)
	if err != nil {
		return err
	}
	return display.EmitNotice(level, message, emit)
}

// nestedNotice shows the message of an error object.
func nestedNotice(fields map[string]providerjson.Value, parent providerjson.Value, name string, emit display.Emit) error {
	failure, err := field.Required(fields, parent, name)
	if err != nil {
		return err
	}
	message, err := failure.Object("message")
	if err != nil {
		return err
	}
	return notice(display.Error, message, failure, "message", emit)
}

func objectNotice(object providerjson.Value, name string, emit display.Emit) error {
	fields, err := object.Object(name)
	if err != nil {
		return err
	}
	return nestedNotice(fields, object, name, emit)
}
