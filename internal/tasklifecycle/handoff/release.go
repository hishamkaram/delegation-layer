// Package handoff releases session claims for validated terminal tasks.
package handoff

import (
	"context"
	"errors"

	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectionwait"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/handoff/internal/releasewait"
)

// Release rotates a predecessor session only after the
// current task has a validated terminal winner and its runner lease is gone.
// A nil outcome deliberately retains the claim because there is no durable
// evidence that permits a successor to continue the conversation.
func Release(td *taskdir.TaskDir, req *taskspec.TaskRecord, outcome *taskoutcome.OutcomeRecord) error {
	return ReleaseContext(context.Background(), td, req, outcome)
}

// ReleaseContext bounds acquisition contention by the caller's remaining time.
func ReleaseContext(ctx context.Context, td *taskdir.TaskDir, req *taskspec.TaskRecord, outcome *taskoutcome.OutcomeRecord) error {
	if td == nil || req == nil || req.PriorSession == nil || outcome == nil {
		return nil
	}
	if ctx == nil {
		return context.Canceled
	}
	// TaskDir owns claims and proof checks. Only pure acquisition contention
	// permits waiting; any cleanup fault may retain a lease and must return.
	acquisition, cancel := context.WithTimeout(ctx, releasewait.AcquisitionLimit)
	defer cancel()
	deadline, _ := acquisition.Deadline()
	var priorContention error
	for {
		err := td.ReleaseSessionContext(acquisition, req.Provider, req.PriorSession.ConversationID, outcome.EvidenceSHA256)
		if !releasewait.Contended(err) {
			return releasewait.RetainContention(err, priorContention, acquisition.Err())
		}
		priorContention = err
		if !collectionwait.Next(acquisition, deadline) {
			return errors.Join(err, acquisition.Err())
		}
	}
}
