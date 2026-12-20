package runnerrecovery

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/publicationview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/handoff"
)

// Handle settles terminal and sealed work and refuses a duplicate start.
// A false result leaves fresh launch preparation to the caller.
func Handle(response *controlresponse.Envelope, td *taskdir.TaskDir, inspection *taskfacts.TaskInspection, req *taskspec.TaskRecord, meta *metarecord.MetaRecord) (bool, error) {
	if inspection.Terminal() {
		return true, handoff.Release(td, req, inspection.Outcome)
	}
	if !inspection.SealExists {
		if inspection.StartExists {
			return true, task.ErrAlreadyStarted
		}
		return false, nil
	}
	// A valid seal is recoverable without another provider Start. Collection
	// resolves the exact registered predicate and never needs the profile.
	outcome, cleanupErr, collectErr := td.Collect(meta.Predicate)
	if outcome == nil {
		return true, prooferr.Classify(task.ErrNoSeal, cleanupErr, collectErr)
	}
	publicationview.ForRunner(response, outcome)
	releaseErr := handoff.Release(td, req, outcome)
	return true, errors.Join(cleanupErr, collectErr, releaseErr)
}
