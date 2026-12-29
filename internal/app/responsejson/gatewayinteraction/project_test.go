package gatewayinteraction_test

import (
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/responsejson/gatewayinteraction"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
)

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
