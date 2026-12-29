package interactionpage

import (
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/reason"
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
// An accepted request or message must also fit as it will end: every delivery
// that can still change with its longest reason, and then the closed state.
func validateInteractionSnapshotSize(state taskinteraction.InteractionState) error {
	if !state.Closed {
		state.Deliveries = longestDeliveries(state.Deliveries)
		state = taskinteraction.Ended(state)
	}
	encoded, err := controlrecord.MarshalCanonical(state)
	if err != nil {
		return err
	}
	if len(encoded) > interactionStateBytes {
		return controlrecord.ErrControlRecordTooBig
	}
	return nil
}

func longestDeliveries(deliveries []taskinteraction.InteractionDelivery) []taskinteraction.InteractionDelivery {
	longest := slices.Clone(deliveries)
	for index := range longest {
		if !longest[index].Final() {
			longest[index].State, longest[index].Reason = "acknowledged", strings.Repeat("x", reason.MaxBytes)
		}
	}
	return longest
}
