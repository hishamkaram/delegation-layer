package display

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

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
	return field.Notice(display.Error, message, failure, "message", emit)
}

func objectNotice(object providerjson.Value, name string, emit display.Emit) error {
	fields, err := object.Object(name)
	if err != nil {
		return err
	}
	return nestedNotice(fields, object, name, emit)
}
