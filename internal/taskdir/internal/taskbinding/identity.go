package taskbinding

import (
	"time"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

type Identity struct {
	RootID string
	TaskID string
}

func (i Identity) Match(root, id string) error {
	if root != i.RootID || id != i.TaskID {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func (i Identity) MatchOwner(request *taskspec.TaskRecord, expectedSpec, expectedMeta string, owner lifetimefacts.Owner, unlimited bool) error {
	budget, err := request.ExecutionBudget()
	if err != nil {
		return err
	}
	if budget.Unlimited() != unlimited {
		return taskfault.ErrIdentityMismatch
	}
	expectedOwner, err := lifetimerecord.LifetimeTaskOwnerSHA256(expectedSpec, expectedMeta)
	if err != nil {
		return err
	}
	if owner.RootID != i.RootID || owner.TaskID != i.TaskID || owner.Kind != lifetimerecord.LifetimeOwnerTask || owner.SHA256 != expectedOwner {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// Deadline derives persisted execution mode from the task authority.
func Deadline(request *taskspec.TaskRecord, deadline time.Time) (string, bool, error) {
	budget, err := request.ExecutionBudget()
	if err != nil {
		return "", false, err
	}
	if budget.Unlimited() {
		if !deadline.IsZero() {
			return "", false, taskfault.ErrIdentityMismatch
		}
		return "", true, nil
	}
	return deadline.UTC().Format(time.RFC3339Nano), false, nil
}
