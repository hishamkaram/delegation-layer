package dispatchprovider

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func persistedProviderForTask(store *taskdir.Store, taskID string) (provider string, exists bool, err error) {
	saved, exists, err := store.SavedRequest(taskID)
	if err != nil {
		return "", exists, fmt.Errorf("existing task cannot be reused for automatic provider selection: %w", err)
	}
	if !exists {
		return "", false, nil
	}
	if saved.Provider == "" {
		return "", true, errors.New("existing task has no persisted provider")
	}
	return saved.Provider, true, nil
}
