package interactionview

import (
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// InteractionReader exposes the request and the interaction journal for one task.
type InteractionReader interface {
	PreparedRecords() (*taskspec.TaskRecord, *taskmeta.MetaRecord, error)
	InteractionState() (taskinteraction.InteractionState, error)
}

func ReadInteraction(td InteractionReader) (*taskinteraction.InteractionState, error) {
	req, _, err := td.PreparedRecords()
	if err != nil {
		return nil, err
	}
	if !req.RequestedConfig.Interactive {
		return nil, nil
	}
	state, err := td.InteractionState()
	if err != nil {
		return nil, err
	}
	return &state, nil
}

func InteractionWaiting(state *taskinteraction.InteractionState) bool {
	return state != nil && !state.Closed && len(state.PendingRequests) > 0
}
