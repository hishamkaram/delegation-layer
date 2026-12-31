package streamfield

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

func RequiredString(fields map[string]providerjson.Value, name string, limit int) (string, error) {
	value, ok := fields[name]
	if !ok {
		return "", fmt.Errorf("%s is missing", name)
	}
	text, err := value.String(limit)
	if err != nil || text == "" {
		return "", fmt.Errorf("%s is not a nonempty string", name)
	}
	return text, nil
}

func OptionalString(fields map[string]providerjson.Value, name string, limit int) (string, bool, error) {
	value, ok := fields[name]
	if !ok {
		return "", false, nil
	}
	text, err := value.String(limit)
	if err != nil {
		return "", true, err
	}
	return text, true, nil
}

func OptionalNonnegativeInt(fields map[string]providerjson.Value, name string) (*int64, error) {
	value, ok := fields[name]
	if !ok || providerjson.IsBoundedNull(value) {
		return nil, nil
	}
	raw, err := value.Raw(64)
	if err != nil {
		return nil, err
	}
	number, err := strconv.ParseInt(string(bytes.TrimSpace(raw)), 10, 64)
	if err != nil || number < 0 {
		return nil, fmt.Errorf("%s is not a nonnegative integer", name)
	}
	return &number, nil
}

// OptionalBool distinguishes an absent field from one that is not a boolean.
func OptionalBool(fields map[string]providerjson.Value, name string) (value, present bool, err error) {
	field, ok := fields[name]
	if !ok {
		return false, false, nil
	}
	raw, err := field.Raw(8)
	if err != nil {
		return false, true, err
	}
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		return true, true, nil
	case "false":
		return false, true, nil
	default:
		return false, true, errors.New(name + " is not a boolean")
	}
}

// RequiredBool reads a field that the native contract always writes.
func RequiredBool(fields map[string]providerjson.Value, name string) (bool, error) {
	value, present, err := OptionalBool(fields, name)
	if err != nil {
		return false, err
	}
	if !present {
		return false, fmt.Errorf("%s is missing", name)
	}
	return value, nil
}
