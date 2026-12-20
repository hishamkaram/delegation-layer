package event

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
)

// Event is intentionally small. Unknown event objects are discarded
// after their structure and duplicate keys have been checked.
type Event struct {
	Type   string
	Fields map[string]json.RawMessage
}

func Decode(line []byte) (Event, error) {
	if err := controlrecord.ValidateJSONStructure(line); err != nil {
		return Event{}, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(line, &fields); err != nil {
		return Event{}, fmt.Errorf("decoding event object: %w", err)
	}
	if fields == nil {
		return Event{}, errors.New("event is not a JSON object")
	}
	rawType, ok := fields["type"]
	if !ok {
		return Event{}, errors.New("event type is missing")
	}
	var typeName string
	if err := json.Unmarshal(rawType, &typeName); err != nil || typeName == "" {
		return Event{}, errors.New("event type is not a nonempty string")
	}
	return Event{Type: typeName, Fields: fields}, nil
}

func RequiredString(fields map[string]json.RawMessage, name string) (string, error) {
	value, ok := fields[name]
	if !ok {
		return "", fmt.Errorf("missing %s", name)
	}
	decoded, err := DecodeString(value)
	if err != nil {
		return "", fmt.Errorf("%s is not a string", name)
	}
	return decoded, nil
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
