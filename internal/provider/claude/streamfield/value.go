package streamfield

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

const MaxModelNameBytes = 256

func ValidText(value string) bool {
	return value != "" && strings.TrimSpace(value) != "" && !strings.ContainsRune(value, '\x00') && utf8.ValidString(value)
}

// ValidModelName matches the task usage contract while preserving the native
// spelling exactly. In particular, surrounding whitespace is not a harmless
// formatting difference: it would make the emitted UsageMetadata invalid.
func ValidModelName(value string) bool {
	return ValidText(value) && strings.TrimSpace(value) == value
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

func RequiredString(fields map[string]providerjson.Value, name string, limit int) (string, error) {
	value, ok := fields[name]
	if !ok {
		return "", fmt.Errorf("missing %s", name)
	}
	text, err := value.String(limit)
	if err != nil {
		return "", fmt.Errorf("%s is not a string: %w", name, err)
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
		return "", true, fmt.Errorf("%s is not a string: %w", name, err)
	}
	return text, true, nil
}

func RequiredText(fields map[string]providerjson.Value, name string, limit int) (string, error) {
	text, err := RequiredString(fields, name, limit)
	if err != nil || !ValidText(text) {
		return "", fmt.Errorf("%s is invalid", name)
	}
	return text, nil
}

func RequiredBool(fields map[string]providerjson.Value, name string) (bool, error) {
	value, ok := fields[name]
	if !ok {
		return false, fmt.Errorf("missing %s", name)
	}
	raw, err := value.Raw(8)
	if err != nil {
		return false, err
	}
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, errors.New("value is not a JSON boolean")
	}
}
