package event

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/provider/pi/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

type Record struct {
	Type   string
	Fields map[string]providerjson.Value
	Value  providerjson.Value
}

func DecodeRecord(value providerjson.Value, nativeOutcome bool) (Record, error) {
	base, err := value.Object("type")
	if err != nil {
		return Record{}, err
	}
	typeName, err := streamfield.RequiredString(base, "type", 128)
	if err != nil {
		return Record{}, errors.New("event type is not a nonempty string")
	}
	fields, err := value.Object(piCurrentSelectedFields(typeName, nativeOutcome)...)
	if err != nil {
		return Record{}, err
	}
	return Record{Type: typeName, Fields: fields, Value: value}, nil
}
