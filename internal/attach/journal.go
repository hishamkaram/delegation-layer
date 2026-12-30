package attach

import (
	"context"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// journal answers the state reader from the interaction records this watch has
// read, so the state never knows less or more than the records that follow it.
type journal struct {
	*taskdir.ReadOnlyStore
	follower *taskdir.InteractionFollower
	unsent   []taskinteraction.InteractionEvent
	fault    error
	// observed is nil for a task that cannot ask questions.
	observed *taskinteraction.InteractionState
}

func newJournal(store *taskdir.ReadOnlyStore, id string) *journal {
	return &journal{ReadOnlyStore: store, follower: store.FollowInteraction(id)}
}

// read reports whether records arrived. A failure stays in fault until the
// records before it were sent.
func (j *journal) read(ctx context.Context) bool {
	if j.fault != nil {
		return false
	}
	var events []taskinteraction.InteractionEvent
	events, j.fault = j.follower.Read(ctx)
	j.unsent = append(j.unsent, events...)
	return len(events) > 0
}

func (j *journal) take() []taskinteraction.InteractionEvent {
	unsent := j.unsent
	j.unsent = nil
	return unsent
}

func (j *journal) ReadTaskInteractionState(ctx context.Context, _ string) (*taskinteraction.InteractionState, error) {
	var err error
	j.observed, err = j.follower.State(ctx)
	return j.observed, err
}
