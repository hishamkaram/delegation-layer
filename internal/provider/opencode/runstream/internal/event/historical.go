package event

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/outputcheck"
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
	if err := json.Unmarshal(line, &fields); err != nil || fields == nil {
		return Historical{}, errors.New("event is not a JSON object")
	}
	typeName, err := String(fields, "type")
	if err != nil || typeName == "" {
		return Historical{}, errors.New("event type is not a nonempty string")
	}
	return Historical{Type: typeName, Fields: fields}, nil
}

func SessionID(fields map[string]json.RawMessage) (string, error) {
	sessionID, err := String(fields, "sessionID")
	if err != nil {
		return "", errors.New("event sessionID is missing or not a string")
	}
	if !outputcheck.ValidSessionID(sessionID) {
		return "", errors.New("event sessionID is invalid")
	}
	return sessionID, nil
}

func Object(fields map[string]json.RawMessage, name string) (map[string]json.RawMessage, error) {
	raw, ok := fields[name]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, fmt.Errorf("missing %s object", name)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return nil, fmt.Errorf("%s is not an object", name)
	}
	return object, nil
}

func String(fields map[string]json.RawMessage, name string) (string, error) {
	raw, ok := fields[name]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", fmt.Errorf("missing %s", name)
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("%s is not a string", name)
	}
	return value, nil
}

func OptionalString(fields map[string]json.RawMessage, name string) (string, bool) {
	raw, ok := fields[name]
	if !ok {
		return "", false
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return "", true
	}
	return value, true
}
