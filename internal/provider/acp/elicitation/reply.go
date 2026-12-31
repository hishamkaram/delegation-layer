package elicitation

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task/interaction/dismissal"
)

const (
	// InvalidParams is the JSON-RPC code for a request with ErrMode.
	InvalidParams = -32602
	// RequestCancelled is the ACP code for a request its sender withdrew.
	RequestCancelled = -32800
)

// Reply is the result of one Method request. Content is present only in an
// accepted form and maps each answered field to its value.
type Reply struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitzero"`
}

// Declined refuses a form Delegate cannot show.
func Declined() Reply { return Reply{Action: "decline"} }

// Reply builds the result for a checked answer. An empty action accepts the form
// with these answers. A field without one is left out, or sent empty when the
// provider requires the field but no choice.
func (f Form) Reply(action string, answers map[string][]string) (Reply, error) {
	switch action {
	case dismissal.Decline:
		return Declined(), nil
	case dismissal.Cancel:
		return Reply{Action: "cancel"}, nil
	case "":
	default:
		return Reply{}, dismissal.ErrInvalid
	}
	content := make(map[string]any, len(answers))
	for _, field := range f.Fields {
		values, answered := answers[field.Key]
		switch {
		case !answered && field.Required && field.mayBeEmpty():
			content[field.Key] = []string{}
		case !answered:
		case field.Kind == Several:
			content[field.Key] = values
		case len(values) == 1:
			content[field.Key] = values[0]
		default:
			return Reply{}, fmt.Errorf("field %q takes one answer", field.Key)
		}
	}
	return Reply{Action: "accept", Content: content}, nil
}
