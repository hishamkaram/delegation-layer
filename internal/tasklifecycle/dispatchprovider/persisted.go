package dispatchprovider

import (
	"errors"
	"fmt"

	admissionselection "github.com/hishamkaram/delegation-layer/internal/admission/selection"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// persistedChoice reads the provider and mode a saved task was settled with.
func persistedChoice(store *taskdir.Store, taskID string) (choice admissionselection.Choice, exists bool, err error) {
	saved, exists, err := store.SavedRequest(taskID)
	if err != nil {
		return choice, exists, fmt.Errorf("existing task cannot be reused for automatic provider selection: %w", err)
	}
	if !exists {
		return choice, false, nil
	}
	if saved.Provider == "" {
		return choice, true, errors.New("existing task has no persisted provider")
	}
	return admissionselection.Choice{Provider: saved.Provider, Interactive: saved.RequestedConfig.Interactive}, true, nil
}
