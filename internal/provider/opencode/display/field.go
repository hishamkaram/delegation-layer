package display

import (
	"errors"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
)

// maxIdentifierBytes lets a child session ID and an item ID fit in one item key.
const maxIdentifierBytes = display.MaxNameBytes/2 - 1

// object returns the named members of a required object field.
func object(fields map[string]providerjson.Value, parent providerjson.Value, name string, members ...string) (map[string]providerjson.Value, error) {
	value, err := field.Required(fields, parent, name)
	if err != nil {
		return nil, err
	}
	return value.Object(members...)
}

func identifier(fields map[string]providerjson.Value, parent providerjson.Value, name string) (string, error) {
	value, err := field.Required(fields, parent, name)
	if err != nil {
		return "", err
	}
	return value.String(maxIdentifierBytes)
}

// failureNotice shows the most exact message of an error object: ACP and
// OpenCode 2 put it at the top, OpenCode 1 under data next to a name.
func failureNotice(failure providerjson.Value, emit display.Emit) error {
	fields, err := failure.Object("message", "data", "name")
	if err != nil {
		return err
	}
	if direct, ok := field.Present(fields, "message"); ok {
		return display.EmitNotice(display.Error, direct, emit)
	}
	message, err := nested(fields, "message", "data")
	if err != nil {
		return err
	}
	if message != nil {
		return display.EmitNotice(display.Error, *message, emit)
	}
	name, err := field.Required(fields, failure, "name")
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
		value, ok := field.Present(fields, step)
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
	value, ok := field.Present(fields, name)
	if !ok {
		return nil, nil
	}
	return &value, nil
}
