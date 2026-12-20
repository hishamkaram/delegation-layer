package wire

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// DecodeAdvisory validates the complete record syntax while
// selecting its type and rejects duplicate selected fields, including
// case-folded aliases, at every level the policy reads. Opaque tool, content,
// and extension payloads are not checked for unique keys. Host control
// records stay strict as a whole: the interactive host consumes them,
// including a question input it echoes back to the provider.
func DecodeAdvisory(value providerjson.Value) (Event, error) {
	typeName, err := claudeCurrentEventType(value)
	if err != nil {
		return Event{}, err
	}
	if isClaudeHostControlEvent(typeName) {
		if err = value.ValidateUniqueKeys(); err != nil {
			return Event{}, err
		}
	}
	event, err := projectClaudeCurrentEvent(value, typeName, true)
	if err != nil {
		return Event{}, err
	}
	selectClaudeAdvisoryInitModel(event)
	return event, nil
}

func isClaudeHostControlEvent(typeName string) bool {
	switch typeName {
	case "control_request", "control_response", "control_cancel_request":
		return true
	default:
		return false
	}
}

// selectClaudeAdvisoryInitModel adds the init model, the only advisory init
// field with a consumer, when its key is unambiguous. An ambiguous key is
// dropped like any other malformed advisory field.
func selectClaudeAdvisoryInitModel(event Event) {
	if !IsInit(event) {
		return
	}
	selected, err := event.Value.Object("model")
	if err != nil {
		return
	}
	if model, present := selected["model"]; present {
		event.Fields["model"] = model
	}
}

func IsInit(event Event) bool {
	subtype, present, err := streamfield.OptionalString(event.Fields, "subtype", 256)
	return event.TypeName == "system" && err == nil && present && subtype == "init"
}
