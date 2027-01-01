package interactionjournal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionpage"
)

const (
	maxInteractionRecords   = 8192
	maxInteractionBytes     = 16 * controlrecord.MaxControlRecordSize
	interactionCloseReserve = 512
)

type Snapshot struct {
	taskinteraction.InteractionState
	encodedBytes int
}

type Record struct {
	SchemaVersion int                              `json:"schema_version"`
	RootID        string                           `json:"root_id"`
	TaskID        string                           `json:"task_id"`
	Event         taskinteraction.InteractionEvent `json:"event"`
}

func New() Snapshot {
	return Snapshot{InteractionState: taskinteraction.InteractionState{PendingRequests: []taskinteraction.InteractionRequest{}, Deliveries: []taskinteraction.InteractionDelivery{}}}
}

func Name(sequence uint64) string { return fmt.Sprintf("%020d.json", sequence) }

// Sequence is the inverse of Name. Other files are not records.
func Sequence(name string) (sequence uint64, record bool) {
	sequence, err := strconv.ParseUint(strings.TrimSuffix(name, ".json"), 10, 64)
	return sequence, err == nil && name == Name(sequence)
}

func (state *Snapshot) Apply(root, id string, sequence uint64, data []byte) (taskinteraction.InteractionEvent, error) {
	var record Record
	var err error
	state.encodedBytes += len(data)
	if state.encodedBytes > maxInteractionBytes || sequence > maxInteractionRecords {
		return taskinteraction.InteractionEvent{}, controlrecord.ErrControlRecordTooBig
	}
	if err = controlrecord.DecodeStrict(data, &record); err != nil {
		return taskinteraction.InteractionEvent{}, err
	}
	if record.SchemaVersion != task.SchemaVersion || record.RootID != root || record.TaskID != id || record.Event.Sequence != sequence {
		return taskinteraction.InteractionEvent{}, taskfault.ErrIdentityMismatch
	}
	if err = taskinteraction.ApplyInteractionEvent(&state.InteractionState, record.Event); err != nil {
		if errors.Is(err, taskfault.ErrUnsupportedSchema) {
			return taskinteraction.InteractionEvent{}, err
		}
		// Encode accepted every saved event, so a refusal here is damage and
		// not the refusal of a new message.
		return taskinteraction.InteractionEvent{}, prooferr.Classify(task.ErrEvidenceFault, err)
	}
	return record.Event, nil
}

func (state Snapshot) Encode(root, id string, event taskinteraction.InteractionEvent) (string, []byte, error) {
	event.Sequence = state.Cursor + 1
	if err := taskinteraction.ApplyInteractionEvent(&state.InteractionState, event); err != nil {
		return "", nil, err
	}
	data, err := controlrecord.MarshalCanonical(Record{task.SchemaVersion, root, id, event})
	if err != nil {
		return "", nil, err
	}
	if err = interactionpage.CheckSize(data, state.InteractionState, maxInteractionRecords); err != nil {
		return "", nil, err
	}
	reserve := interactionCloseReserve
	if event.Kind == "closed" {
		reserve = 0
	}
	if state.encodedBytes+len(data)+reserve > maxInteractionBytes || state.Cursor > maxInteractionRecords || (state.Cursor == maxInteractionRecords && event.Kind != "closed") {
		return "", nil, controlrecord.ErrControlRecordTooBig
	}
	return Name(event.Sequence), data, nil
}

// TooLargeAlone reports an event that this turn could not take even as its
// first one. Any other event that does not fit found an interaction too full.
func (state Snapshot) TooLargeAlone(root, id string, event taskinteraction.InteractionEvent) bool {
	empty := New()
	empty.TurnID, empty.Capabilities, empty.Deadline = state.TurnID, state.Capabilities, state.Deadline
	_, _, err := empty.Encode(root, id, event)
	return errors.Is(err, controlrecord.ErrControlRecordTooBig)
}

func Transcript(events []taskinteraction.InteractionEvent) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	for _, event := range events {
		if err := encoder.Encode(event); err != nil {
			return nil, err
		}
	}
	return buffer.Bytes(), nil
}
