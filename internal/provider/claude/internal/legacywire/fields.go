package legacywire

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

func RequiredString(fields map[string]json.RawMessage, name string) (string, error) {
	raw, ok := fields[name]
	if !ok {
		return "", fmt.Errorf("missing %s", name)
	}
	return DecodeString(raw)
}

func OptionalString(fields map[string]json.RawMessage, name string) (string, bool) {
	value, present, valid := ReadOptionalString(fields, name)
	return value, present && valid
}

func ReadOptionalString(fields map[string]json.RawMessage, name string) (string, bool, bool) {
	raw, ok := fields[name]
	if !ok {
		return "", false, true
	}
	value, err := DecodeString(raw)
	if err != nil {
		return "", true, false
	}
	return value, true, true
}

func OptionalStringField(fields map[string]json.RawMessage, name string) (string, bool, error) {
	raw, ok := fields[name]
	if !ok {
		return "", false, nil
	}
	value, err := DecodeString(raw)
	if err != nil {
		return "", true, err
	}
	return value, true, nil
}

func OptionalStringOrNull(fields map[string]json.RawMessage, name string) (string, bool, bool, error) {
	raw, ok := fields[name]
	if !ok {
		return "", false, false, nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", true, true, nil
	}
	value, err := DecodeString(raw)
	if err != nil {
		return "", true, false, err
	}
	return value, true, false, nil
}

func RequiredBool(fields map[string]json.RawMessage, name string) (bool, error) {
	raw, ok := fields[name]
	if !ok {
		return false, fmt.Errorf("missing %s", name)
	}
	trimmed := bytes.TrimSpace(raw)
	if !bytes.Equal(trimmed, []byte("true")) && !bytes.Equal(trimmed, []byte("false")) {
		return false, errors.New("value is not a JSON boolean")
	}
	var value bool
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return false, err
	}
	return value, nil
}

func DecodeString(raw json.RawMessage) (string, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", errors.New("null is not a string")
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", err
	}
	return value, nil
}
