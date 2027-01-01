package unsent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// MaxSize bounds the encoded record. A terminal keeps at most 4 MiB of drafts,
// and encoding can double the size of ordinary text.
const MaxSize = 16 << 20

type file struct {
	SchemaVersion int    `json:"schema_version"`
	RootID        string `json:"root_id"`
	TaskID        string `json:"task_id"`
	Written
}

// Encode binds what is written to its task.
func Encode(rootID, taskID string, written Written) ([]byte, error) {
	if err := written.validate(); err != nil {
		return nil, err
	}
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(file{SchemaVersion: task.SchemaVersion, RootID: rootID, TaskID: taskID, Written: written}); err != nil {
		return nil, err
	}
	if data.Len() > MaxSize {
		return nil, fmt.Errorf("the unsent text takes more than %d MiB", MaxSize>>20)
	}
	return data.Bytes(), nil
}

// Decode reads what Encode wrote for the same task.
func Decode(rootID, taskID string, data []byte) (Written, error) {
	var kept file
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&kept); err != nil {
		return Written{}, prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("unsent text: %w", err))
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return Written{}, fmt.Errorf("%w: unsent text has trailing data", task.ErrEvidenceFault)
	}
	switch {
	case kept.SchemaVersion != task.SchemaVersion:
		return Written{}, fmt.Errorf("%w: unsent text schema %d", recordfault.ErrUnsupportedSchema, kept.SchemaVersion)
	case kept.RootID != rootID || kept.TaskID != taskID:
		return Written{}, fmt.Errorf("%w: unsent text of another task", recordfault.ErrIdentityMismatch)
	}
	return kept.Written, kept.validate()
}

func (w Written) validate() error {
	if err := validate(w.Drafts); err != nil {
		return err
	}
	if slices.ContainsFunc(w.Drafts, func(draft Draft) bool { return w.Hides(draft.Place) }) {
		return fmt.Errorf("%w: unsent draft beside what was made from its place", task.ErrEvidenceFault)
	}
	if w.Letter != nil {
		if err := recordid.ValidateTaskID(w.Letter.Message.ID); err != nil {
			return fmt.Errorf("unsent message: %w", err)
		}
		if err := validate(w.Letter.Drafts); err != nil {
			return err
		}
	}
	if w.Start != nil {
		if err := recordid.ValidateTaskID(w.Start.TaskID); err != nil {
			return fmt.Errorf("unsettled continuation: %w", err)
		}
	}
	return nil
}

func validate(drafts []Draft) error {
	for index, draft := range drafts {
		switch draft.Use {
		case Guidance, Brief, Budget:
			if draft.Question != 0 || draft.Part != 0 || len(draft.Picked) > 0 {
				return fmt.Errorf("%w: unsent %s names a question", task.ErrEvidenceFault, draft.Use)
			}
		case Answer:
			if draft.Question == 0 || draft.Part < 0 || slices.ContainsFunc(draft.Picked, func(position int) bool { return position < 0 }) {
				return fmt.Errorf("%w: unsent answer fits no question", task.ErrEvidenceFault)
			}
		default:
			return fmt.Errorf("%w: unsent text of an unknown use", task.ErrEvidenceFault)
		}
		if slices.ContainsFunc(drafts[:index], func(other Draft) bool { return other.Place == draft.Place }) {
			return fmt.Errorf("%w: two unsent drafts in one place", task.ErrEvidenceFault)
		}
	}
	return nil
}
