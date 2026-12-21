package legacywire

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
)

// parsedEvent deliberately retains only the top-level object fields needed by
// the state machine. Unknown event payloads are discarded after structural and
// duplicate-key validation, so provider text cannot accumulate in parser state.
type Event struct {
	TypeName string
	Fields   map[string]json.RawMessage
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
	typeName, err := RequiredString(fields, "type")
	if err != nil || typeName == "" {
		return Event{}, errors.New("event type is not a nonempty string")
	}
	return Event{TypeName: typeName, Fields: fields}, nil
}
