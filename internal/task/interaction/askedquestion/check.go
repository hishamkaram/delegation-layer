// Package askedquestion refuses an answer that was written for another question
// than the open one. A provider can ask again under a request ID it already used.
package askedquestion

import taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"

// ReplacedError refuses a reply that names another question than the open one.
type ReplacedError struct{}

func (*ReplacedError) Error() string {
	return taskinteraction.ErrInteractionRequest.Error() + ": the open question with this request ID is not the one the reply names"
}

func (*ReplacedError) Unwrap() error { return taskinteraction.ErrInteractionRequest }

// Check returns the check of a reply to the question that the event with this
// sequence asked. Zero means that the sender did not say which question it saw;
// then every open question with the reply's request ID will do.
func Check(sequence uint64) func(taskinteraction.InteractionMessage, taskinteraction.InteractionState) error {
	return func(message taskinteraction.InteractionMessage, state taskinteraction.InteractionState) error {
		if sequence == 0 || message.Kind != "reply" {
			return nil
		}
		for _, open := range state.PendingRequests {
			if open.ID == message.RequestID && open.Sequence != sequence {
				return &ReplacedError{}
			}
		}
		return nil
	}
}
