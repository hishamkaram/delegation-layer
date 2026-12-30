package attach

import (
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
)

const nativeHint = "This release cannot show this provider's output in the common form. Add --native to see it as the provider wrote it."

func (s *session) sendState(current activity.State) error {
	state := record.State{Activity: current, Accepts: accepts(current, s.journal.observed), Questions: []taskinteraction.InteractionRequest{}, Output: s.form}
	if s.journal.observed != nil && current.RunnerActive() {
		state.Questions = append(state.Questions, s.journal.observed.PendingRequests...)
	}
	if s.form == record.NativeOnly && !s.cursor.Native {
		state.OutputHint = nativeHint
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if string(encoded) == s.state {
		return nil
	}
	s.state = string(encoded)
	return s.send(record.Record{Type: record.TypeState, State: &state})
}

// accepts lists what a person can do with the task now.
func accepts(current activity.State, interaction *taskinteraction.InteractionState) []string {
	accepted := []string{"watch"}
	if interaction == nil || interaction.Closed || interaction.TurnID == "" || !current.RunnerActive() {
		return accepted
	}
	if interaction.Capabilities.Clarification {
		accepted = append(accepted, "reply")
	}
	if interaction.Capabilities.Steering {
		accepted = append(accepted, "steer")
	}
	return accepted
}
