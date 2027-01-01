package attach

import (
	"encoding/json"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
)

const nativeHint = "This release cannot show this provider's output in the common form. Add --native to see it as the provider wrote it."

func (s *session) sendState(current activity.State) error {
	accepted, refused := takes(current, s.request.RequestedConfig.Interactive, s.journal.observed)
	state := record.State{Activity: current, Accepts: accepted, Unavailable: refused, Questions: []taskinteraction.InteractionRequest{}, Output: s.form}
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
	// The public form leaves out the sequence that tells a question from the same
	// one asked again.
	shown := string(encoded)
	for _, question := range state.Questions {
		shown += fmt.Sprintf(" %d", question.Sequence)
	}
	if shown == s.state {
		return nil
	}
	s.state = shown
	return s.send(record.Record{Type: record.TypeState, State: &state})
}

// takes lists what a person can do with the task now, and why a task that has
// not ended takes no reply or steer. An interactive task has no interaction
// before its launch.
func takes(current activity.State, interactive bool, interaction *taskinteraction.InteractionState) ([]string, map[string]taskinteraction.UnavailableReason) {
	accepted, refused := []string{"watch"}, map[string]taskinteraction.UnavailableReason{}
	if !current.RunnerActive() || interaction != nil && interaction.Closed {
		return accepted, nil
	}
	for _, kind := range []string{"reply", "steer"} {
		var reason taskinteraction.UnavailableReason
		switch {
		case !interactive:
			reason = taskinteraction.NotInteractive
		case current.Name == activity.Queued:
			reason = taskinteraction.NotStarted
		case interaction == nil:
			reason = taskinteraction.NotReady
		default:
			reason = interaction.Refuses(kind)
		}
		if reason == "" {
			accepted = append(accepted, kind)
		} else {
			refused[kind] = reason
		}
	}
	return accepted, refused
}
