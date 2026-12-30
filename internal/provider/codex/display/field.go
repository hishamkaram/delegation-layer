package display

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
)

// maxIdentifierBytes lets a thread, a turn and an item ID fit in one item key.
const maxIdentifierBytes = display.MaxNameBytes/3 - 1

// present returns a field that Codex sent with a value; null means none.
func present(fields map[string]providerjson.Value, name string) (providerjson.Value, bool) {
	value, ok := fields[name]
	return value, ok && !providerjson.IsBoundedNull(value)
}

func required(fields map[string]providerjson.Value, parent providerjson.Value, name string) (providerjson.Value, error) {
	value, ok := present(fields, name)
	if !ok {
		return value, &fieldfault.FieldError{Code: "missing_field", Offset: parent.Start, Field: name}
	}
	return value, nil
}

func identifier(fields map[string]providerjson.Value, parent providerjson.Value, name string) (string, error) {
	value, err := required(fields, parent, name)
	if err != nil {
		return "", err
	}
	return value.String(maxIdentifierBytes)
}

// text returns the start of a string field, or nothing when Codex sent none.
func text(fields map[string]providerjson.Value, name string, limit int) (string, bool, error) {
	value, ok := present(fields, name)
	if !ok {
		return "", false, nil
	}
	return display.Head(value, limit)
}

func notice(level display.Level, fields map[string]providerjson.Value, parent providerjson.Value, name string, emit display.Emit) error {
	message, err := required(fields, parent, name)
	if err != nil {
		return err
	}
	return display.EmitNotice(level, message, emit)
}

// nestedNotice shows the message of an error object.
func nestedNotice(fields map[string]providerjson.Value, parent providerjson.Value, name string, emit display.Emit) error {
	failure, err := required(fields, parent, name)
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
