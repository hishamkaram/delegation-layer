// Package field reads the fields of one provider object for display.
package field

import (
	"io"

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
