package event

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

func RecordString(fields map[string]providerjson.Value, name string, limit int) (string, error) {
	value, ok := fields[name]
	if !ok {
		return "", fmt.Errorf("missing %s", name)
	}
	text, err := value.String(limit)
	if err != nil {
		return "", fmt.Errorf("%s is not a string", name)
	}
	return text, nil
}

func OptionalRecordString(fields map[string]providerjson.Value, name string, limit int) (string, bool, error) {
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

type Record struct {
	Type   string
	Fields map[string]providerjson.Value
}

func DecodeRecord(value providerjson.Value) (Record, error) {
	base, err := value.Object("type", "sessionID")
	if err != nil {
		return Record{}, err
	}
	typeName, err := RecordString(base, "type", 128)
	if err != nil || typeName == "" {
		return Record{}, errors.New("event type is not a nonempty string")
	}
	names := []string{"sessionID"}
	switch typeName {
	case StepStart, Text, Reasoning, ToolUse, StepFinish:
		names = append(names, "part")
	case Failure:
		names = append(names, "error")
	}
	fields, err := value.Object(names...)
	if err != nil {
		return Record{}, err
	}
	return Record{Type: typeName, Fields: fields}, nil
}
