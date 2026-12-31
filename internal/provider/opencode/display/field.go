package display

import (
	"errors"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
)

// maxIdentifierBytes lets a child session ID and an item ID fit in one item key.
const maxIdentifierBytes = display.MaxNameBytes/2 - 1

// present returns a field that OpenCode sent with a value; null means none.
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

// object returns the named members of a required object field.
func object(fields map[string]providerjson.Value, parent providerjson.Value, name string, members ...string) (map[string]providerjson.Value, error) {
	value, err := required(fields, parent, name)
	if err != nil {
		return nil, err
	}
	return value.Object(members...)
}

func identifier(fields map[string]providerjson.Value, parent providerjson.Value, name string) (string, error) {
	value, err := required(fields, parent, name)
	if err != nil {
		return "", err
	}
	return value.String(maxIdentifierBytes)
}

// text returns the start of a string field, or nothing when OpenCode sent none.
func text(fields map[string]providerjson.Value, name string, limit int) (string, bool, error) {
	value, ok := present(fields, name)
	if !ok {
		return "", false, nil
	}
	return display.Head(value, limit)
}

// failureNotice shows the most exact message of an error object: ACP and
// OpenCode 2 put it at the top, OpenCode 1 under data next to a name.
func failureNotice(failure providerjson.Value, emit display.Emit) error {
	fields, err := failure.Object("message", "data", "name")
	if err != nil {
		return err
	}
	if direct, ok := present(fields, "message"); ok {
		return display.EmitNotice(display.Error, direct, emit)
	}
	message, err := nested(fields, "message", "data")
	if err != nil {
		return err
	}
	if message != nil {
		return display.EmitNotice(display.Error, *message, emit)
	}
	name, err := required(fields, failure, "name")
	if err != nil {
		return err
	}
	return display.EmitNotice(display.Error, name, emit)
}

// exitCode reads the exit code that a command tool leaves in its own metadata.
// Any other tool puts there what it likes, so another shape is no code.
func exitCode(fields map[string]providerjson.Value, path ...string) (*int, error) {
	value, err := nested(fields, "exit", path...)
	if err != nil || value == nil {
		return nil, err
	}
	raw, err := value.Raw(32)
	var shape *fieldfault.FieldError
	if err != nil && !errors.As(err, &shape) {
		return nil, err
	}
	if code, parseErr := strconv.Atoi(string(raw)); err == nil && parseErr == nil {
		return &code, nil
	}
	return nil, nil
}

// nested follows path to an optional member. Nothing is there when a step of the
// path is missing or is not an object.
func nested(fields map[string]providerjson.Value, name string, path ...string) (*providerjson.Value, error) {
	for index, step := range path {
		value, ok := present(fields, step)
		if !ok {
			return nil, nil
		}
		next := name
		if index+1 < len(path) {
			next = path[index+1]
		}
		members, err := value.Object(next)
		var shape *fieldfault.FieldError
		if errors.As(err, &shape) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		fields = members
	}
	value, ok := present(fields, name)
	if !ok {
		return nil, nil
	}
	return &value, nil
}
