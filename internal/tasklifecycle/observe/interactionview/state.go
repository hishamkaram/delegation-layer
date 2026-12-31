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

// ReadInteraction returns the state of an interactive task and the provider that
// asks its questions.
func ReadInteraction(td InteractionReader) (*taskinteraction.InteractionState, string, error) {
	req, _, err := td.PreparedRecords()
	if err != nil {
		return nil, "", err
	}
	if !req.RequestedConfig.Interactive {
		return nil, "", nil
	}
	state, err := td.InteractionState()
	if err != nil {
		return nil, "", err
	}
	return &state, req.Provider, nil
}

func InteractionWaiting(state *taskinteraction.InteractionState) bool {
	return state != nil && !state.Closed && len(state.PendingRequests) > 0
}
