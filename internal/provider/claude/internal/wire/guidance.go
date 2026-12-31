package wire

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

const maxMessageIDBytes = 128

// Echo is host input that Claude printed back when it read it. ID is empty
// when the record names no usable one: such an echo proves nothing.
type Echo struct{ ID string }

// DecodeGuidance is the advisory projection plus the echo of host input and
// the advisory tool list of system/init.
func DecodeGuidance(value providerjson.Value) (Event, error) {
	event, err := DecodeAdvisory(value)
	if err != nil {
		return Event{}, err
	}
	if IsInit(event) {
		selectInitTools(event)
	}
	if event.TypeName == "user" {
		event.Echo, err = decodeEcho(value)
	}
	return event, err
}

func decodeEcho(value providerjson.Value) (*Echo, error) {
	fields, err := value.Object("isReplay", "uuid")
	if err != nil {
		return nil, err
	}
	if _, present := fields["isReplay"]; !present {
		return nil, nil
	}
	replay, err := streamfield.RequiredBool(fields, "isReplay")
	if err != nil {
		return nil, errors.New("user isReplay is not a boolean")
	}
	if !replay {
		return nil, nil
	}
	id, err := streamfield.RequiredText(fields, "uuid", maxMessageIDBytes)
	if err != nil {
		id = ""
	}
	return &Echo{ID: id}, nil
}

// selectInitTools drops an ambiguous key like any other advisory field.
func selectInitTools(event Event) {
	selected, err := event.Value.Object("tools")
	if err != nil {
		return
	}
	if tools, present := selected["tools"]; present {
		event.Fields["tools"] = tools
	}
}
