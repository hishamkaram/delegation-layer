package interactionpage

import (
	"fmt"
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

// RecordTooLargeError means that one record alone passes the limit. A state or
// journal that is full fails with the plain ErrControlRecordTooBig instead.
type RecordTooLargeError struct{ Limit int }

func (e *RecordTooLargeError) Error() string {
	return fmt.Sprintf("interaction record exceeds its limit of %d bytes", e.Limit)
}

func (*RecordTooLargeError) Unwrap() error { return controlrecord.ErrControlRecordTooBig }

func Events(events []taskinteraction.InteractionEvent, state taskinteraction.InteractionState, after uint64) ([]taskinteraction.InteractionEvent, uint64, error) {
	if after > state.Cursor {
		return nil, after, &taskinteraction.CursorPastEndError{Last: state.Cursor}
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

// CheckSize refuses a record that is too long itself or leaves a state that is.
// An open interaction must fit while it stays open, with every delivery that can
// still change at its longest, and as it will end. The two forms differ: a
// journal of the previous release drops its open questions when it ends, but its
// runner still has to write deliveries before that. No record follows
// lastSequence, so its cursor is the longest one.
func CheckSize(data []byte, state taskinteraction.InteractionState, lastSequence uint64) error {
	if len(data) > interactionPageBytes {
		return &RecordTooLargeError{Limit: interactionPageBytes}
	}
	if state.Closed {
		return checkStateSize(state)
	}
	state.Cursor = lastSequence
	state.Deliveries = longestDeliveries(state.Deliveries)
	if err := checkStateSize(state); err != nil {
		return err
	}
	return checkStateSize(taskinteraction.Ended(state))
}

// checkStateSize reserves response space for the full state, an event page and
// the CLI envelope.
func checkStateSize(state taskinteraction.InteractionState) error {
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
