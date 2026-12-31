package display

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// maxIdentifierBytes lets a thread, a turn and an item ID fit in one item key.
const maxIdentifierBytes = display.MaxNameBytes/3 - 1

func identifier(fields map[string]providerjson.Value, parent providerjson.Value, name string) (string, error) {
	value, err := field.Required(fields, parent, name)
	if err != nil {
		return "", err
	}
	return value.String(maxIdentifierBytes)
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
	return field.Notice(display.Error, message, failure, "message", emit)
}

func objectNotice(object providerjson.Value, name string, emit display.Emit) error {
	fields, err := object.Object(name)
	if err != nil {
		return err
	}
	return nestedNotice(fields, object, name, emit)
}
