package event

import (
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
)

type Historical struct {
	Type   string
	Fields map[string]json.RawMessage
}

func DecodeHistorical(line []byte) (Historical, error) {
	if err := controlrecord.ValidateJSONStructure(line); err != nil {
		return Historical{}, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(line, &fields); err != nil {
		return Historical{}, fmt.Errorf("decoding Pi event object: %w", err)
	}
	if fields == nil {
		return Historical{}, errors.New("event is not a JSON object")
	}
	typeName, err := String(fields, "type")
	if err != nil || typeName == "" {
		return Historical{}, errors.New("event type is not a nonempty string")
	}
	return Historical{Type: typeName, Fields: fields}, nil
}

func String(fields map[string]json.RawMessage, name string) (string, error) {
	raw, ok := fields[name]
	if !ok {
		return "", fmt.Errorf("%s is missing", name)
	}
	value, err := DecodeString(raw)
	if err != nil || value == "" || !utf8.ValidString(value) {
		return "", fmt.Errorf("%s is not a nonempty string", name)
	}
	return value, nil
}

func DecodeString(raw json.RawMessage) (string, error) {
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", err
	}
	return value, nil
}
