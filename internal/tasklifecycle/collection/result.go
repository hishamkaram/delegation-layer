package collection

import (
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
)

// CollectionResult reports whether the finite observation ended while pending.
// A terminal outcome may still carry an earlier supervisor-pending annotation.
type CollectionResult struct {
	projected.Observation
	Waiting    bool
	Completion *CollectionCompletion
}

// CollectionCompletion records terminal finalization in its existing order:
// publication, optional timeout observation, session release, recovery offer.
// The presentation edge can retain that order without repeating journal reads.
type CollectionCompletion struct {
	Outcome           *taskoutcome.OutcomeRecord
	CollectionError   error
	Continuation      *resumption.ContinuationOffer
	ReleaseError      error
	RecoveryAvailable *bool
}
