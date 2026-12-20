package storecustody

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func CloseAfter(store *taskdir.Store, cause error) error {
	if Retained(cause, store) {
		return cause
	}
	return errors.Join(cause, store.Close())
}
