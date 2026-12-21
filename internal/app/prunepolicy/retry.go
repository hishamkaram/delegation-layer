package prunepolicy

import (
	"github.com/hishamkaram/delegation-layer/internal/task/lockcontention"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

const (
	NextReport = "stop_and_report"
	NextRerun  = "rerun_prune"
)

func BusyOnly(err error) bool {
	return !taskdir.CleanupFault(err) && lockcontention.Only(err)
}
