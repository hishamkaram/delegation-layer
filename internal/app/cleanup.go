package app

import (
	"github.com/hishamkaram/delegation-layer/internal/app/observationclose"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func closeObservationStore(result *commandResult, store *taskdir.Store) {
	result.response, result.code, result.err = observationclose.Store(result.response, result.code, result.err, store)
}
