// Package field reads the fields of a provider's output that people are shown.
package field

import (
	"errors"
	"io"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
)

// MaxIdentifierBytes lets three provider IDs fit in one item key.
const MaxIdentifierBytes = display.MaxNameBytes/3 - 1

// Present returns a field that the provider sent with a value; null means none.
func Present(fields map[string]providerjson.Value, name string) (providerjson.Value, bool) {
	value, ok := fields[name]
	return value, ok && !providerjson.IsBoundedNull(value)
}

// Required returns a field of parent, or the fault that names the missing one.
func Required(fields map[string]providerjson.Value, parent providerjson.Value, name string) (providerjson.Value, error) {
	value, ok := Present(fields, name)
	if !ok {
		return value, &fieldfault.FieldError{Code: "missing_field", Offset: parent.Start, Field: name}
	}
	return value, nil
}

// Identifier returns a required, bounded ID.
func Identifier(fields map[string]providerjson.Value, parent providerjson.Value, name string) (string, error) {
	value, err := Required(fields, parent, name)
	if err != nil {
		return "", err
	}
	return value.String(MaxIdentifierBytes)
}

// Text returns the start of a string field, or nothing when there is none.
func Text(fields map[string]providerjson.Value, name string, limit int) (text string, truncated bool, err error) {
	value, ok := Present(fields, name)
	if !ok {
		return "", false, nil
	}
	return display.Head(value, limit)
}

// IsString says whether a value is a string, for fields that hold either a
// string or something else.
func IsString(value providerjson.Value) (bool, error) {
	var first [1]byte
	if _, err := io.ReadFull(io.NewSectionReader(value.Reader, value.Start, 1), first[:]); err != nil {
		return false, err
	}
	return first[0] == '"', nil
}

// Notice shows a string field of parent as what the provider says itself.
func Notice(level display.Level, fields map[string]providerjson.Value, parent providerjson.Value, name string, emit display.Emit) error {
	message, err := Required(fields, parent, name)
	if err != nil {
		return err
	}
	return display.EmitNotice(level, message, emit)
}

// AddContent joins the texts of a tool result, which is a list of blocks where
// only the text blocks have a text.
func AddContent(output *display.Tail, content providerjson.Value) error {
	return content.Array(func(block providerjson.Value) error { return AddText(output, block, "text") })
}

// AddText adds a string field of object to output, if it has one.
func AddText(output *display.Tail, object providerjson.Value, name string) error {
	fields, err := object.Object(name)
	if err != nil {
		return err
	}
	if written, ok := Present(fields, name); ok {
		return output.Add(written)
	}
	return nil
}

// Object returns the named members of a required object field.
func Object(fields map[string]providerjson.Value, parent providerjson.Value, name string, members ...string) (map[string]providerjson.Value, error) {
	value, err := Required(fields, parent, name)
	if err != nil {
		return nil, err
	}
	return value.Object(members...)
}

// ExitCode reads the exit code that a command tool leaves in the member name of
// its own metadata. Any other tool puts there what it likes, so another shape is
// no code.
func ExitCode(fields map[string]providerjson.Value, name string, path ...string) (*int, error) {
	value, err := Nested(fields, name, path...)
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

// Nested follows path to an optional member. Nothing is there when a step of the
// path is missing or is not an object.
func Nested(fields map[string]providerjson.Value, name string, path ...string) (*providerjson.Value, error) {
	for index, step := range path {
		value, ok := Present(fields, step)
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
	value, ok := Present(fields, name)
	if !ok {
		return nil, nil
	}
	return &value, nil
}
