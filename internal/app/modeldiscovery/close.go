package modeldiscovery

import (
	"github.com/hishamkaram/delegation-layer/internal/app/storecustody"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func CloseStore(cause error, store *taskdir.Store) error {
	if storecustody.Retained(cause, store) {
		return cause
	}
	return JoinCloseFailure(cause, "close-state", store.Close())
}
