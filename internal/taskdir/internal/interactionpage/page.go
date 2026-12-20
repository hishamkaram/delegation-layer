package interactionpage

import (
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

const (
	interactionPageBytes  = controlrecord.MaxControlRecordSize / 2
	interactionStateBytes = controlrecord.MaxControlRecordSize / 4
)

func Events(events []taskinteraction.InteractionEvent, state taskinteraction.InteractionState, after uint64) ([]taskinteraction.InteractionEvent, uint64, error) {
	if after > state.Cursor {
		return nil, after, taskinteraction.ErrInteractionRequest
	}
	end := after
	bytes := 0
	for end < state.Cursor && end-after < 100 {
		encoded, encodeErr := controlrecord.MarshalCanonical(events[end])
		if encodeErr != nil {
			return nil, after, encodeErr
		}
		if end > after && bytes+len(encoded)+1 > interactionPageBytes {
			break
		}
		bytes += len(encoded) + 1
		end++
	}
	return events[after:end], end, nil
}

func CheckSize(data []byte, state taskinteraction.InteractionState) error {
	if len(data) > interactionPageBytes {
		return controlrecord.ErrControlRecordTooBig
	}
	return validateInteractionSnapshotSize(state)
}

// Reserve response space for the full state, an event page and the CLI envelope.
// Check closure as well: rejecting queued messages must remain observable.
func validateInteractionSnapshotSize(state taskinteraction.InteractionState) error {
	state.Deliveries = append([]taskinteraction.InteractionDelivery(nil), state.Deliveries...)
	for range 2 {
		encoded, err := controlrecord.MarshalCanonical(state)
		if err != nil {
			return err
		}
		if len(encoded) > interactionStateBytes {
			return controlrecord.ErrControlRecordTooBig
		}
		if state.Closed {
			return nil
		}
		if err = taskinteraction.ApplyInteractionEvent(&state, taskinteraction.InteractionEvent{Sequence: state.Cursor + 1, Kind: "closed"}); err != nil {
			return err
		}
	}
	return nil
}
