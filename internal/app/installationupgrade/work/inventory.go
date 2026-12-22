// Package work identifies ordinary tasks in an installation's private queue.
// The inventory is a dated observation. Only the supervisor drain owner may
// decide that the queue and all task lifetime owners have become quiescent.
package work

import (
	"errors"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueidentity"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

var ErrUnsupportedWork = errors.New("active supervisor work is not an ordinary task in this root")

type Inventory struct {
	Running []string `json:"running"`
	Queued  []string `json:"queued"`
}

func (inv Inventory) IDs() []string {
	return slices.Concat(inv.Running, inv.Queued)
}

func (inv Inventory) Same(other Inventory) bool {
	return slices.Equal(inv.Running, other.Running) && slices.Equal(inv.Queued, other.Queued)
}

type row struct {
	id  string
	job status.Job
}

// A numeric address or a label alone is never a cancellation target.
// Include ended rows when checking uniqueness to detect reused identities.
func activeRows(rootID string, jobs []status.Job) ([]row, error) {
	counts := queueidentity.LabelCounts(jobs)
	seen := make(map[int64]bool, len(jobs))
	var rows []row
	for _, job := range jobs {
		if job.ID < 0 || seen[job.ID] {
			return nil, task.ErrEvidenceFault
		}
		seen[job.ID] = true
		switch job.State {
		case protocol.StateEnded:
			continue
		case protocol.StateQueued, protocol.StateStashed, protocol.StateRunning:
		case protocol.StateUnknown:
			return nil, protocol.ErrUnknown
		default:
			return nil, task.ErrEvidenceFault
		}
		if job.Label == nil {
			return nil, ErrUnsupportedWork
		}
		if counts[*job.Label] != 1 {
			return nil, task.ErrEvidenceFault
		}
		id, managed, inspection, err := queueidentity.TaskID(*job.Label, rootID)
		if err != nil {
			return nil, err
		}
		if !managed || inspection {
			return nil, ErrUnsupportedWork
		}
		rows = append(rows, row{id: id, job: job})
	}
	return rows, nil
}
