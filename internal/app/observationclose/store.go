package observationclose

import (
	"github.com/hishamkaram/delegation-layer/internal/app/commandclose"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/storecustody"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Store releases an observation store unless an unresolved operation retains it.
func Store(response controlresponse.Envelope, code int, cause error, store *taskdir.Store) (controlresponse.Envelope, int, error) {
	if storecustody.Retained(cause, store) {
		return response, code, cause
	}
	return commandclose.Merge(response, code, cause, store.Close)
}
