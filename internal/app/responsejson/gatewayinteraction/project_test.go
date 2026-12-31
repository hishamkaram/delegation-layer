package gatewayinteraction_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/responsejson/gatewayinteraction"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
)

// An installed Gateway refuses a response with a field it does not know.
func TestGatewayGetsNoFieldNewerThanItsContract(t *testing.T) {
	request := taskinteraction.InteractionRequest{ID: "request", Dismissible: true, Questions: []taskinteraction.InteractionQuestion{{ID: "color", Options: []string{"Blue"}, Multiple: true, Optional: true, MinChoices: 1, MaxChoices: 2}}}
	message := taskinteraction.InteractionMessage{ID: "message", Kind: "reply", RequestID: "request", Action: "decline"}
	position := int64(7)
	state := gatewayinteraction.State(&taskinteraction.InteractionState{PendingRequests: []taskinteraction.InteractionRequest{request}, UnansweredRequests: []taskinteraction.InteractionRequest{request}})
	events := gatewayinteraction.Events([]taskinteraction.InteractionEvent{{Request: &request, StdoutBytes: &position}, {Message: &message}})
	encoded, err := json.Marshal([]any{state, events})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"dismissible", "optional", "min_choices", "max_choices", "action", "stdout_bytes"} {
		if strings.Contains(string(encoded), `"`+field+`"`) {
			t.Errorf("the Gateway response has %q: %s", field, encoded)
		}
	}
	if !request.Dismissible || !request.Questions[0].Optional || request.Questions[0].MaxChoices != 2 || message.Action != "decline" {
		t.Fatalf("projection changed its caller's records: %+v %+v", request, message)
	}
}

func TestGatewayShowsTheLabelsOfAQuestionWithValues(t *testing.T) {
	request := taskinteraction.InteractionRequest{ID: "request", Questions: []taskinteraction.InteractionQuestion{
		{ID: "mode", Choices: []choice.Choice{{Label: "Fast", Value: "opt-7"}, {Label: "Safe", Value: "opt-9"}}},
		{ID: "color", Options: []string{"Blue"}},
	}}
	state := gatewayinteraction.State(&taskinteraction.InteractionState{PendingRequests: []taskinteraction.InteractionRequest{request}})
	events := gatewayinteraction.Events([]taskinteraction.InteractionEvent{{Request: &request}})
	for name, questions := range map[string][]taskinteraction.InteractionQuestion{"state": state.PendingRequests[0].Questions, "event": events[0].Request.Questions} {
		if !slices.Equal(questions[0].Options, []string{"Fast", "Safe"}) || questions[0].Choices != nil || !slices.Equal(questions[1].Options, []string{"Blue"}) {
			t.Errorf("%s: %+v", name, questions)
		}
	}
	if request.Questions[0].Options != nil || len(request.Questions[0].Choices) != 2 {
		t.Fatalf("projection changed the caller's question: %+v", request.Questions[0])
	}
}
