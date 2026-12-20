package submission

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// SubmissionStoreOpener supplies the exact configured record interpreters.
// Admission owns when to open the store and how to validate its inspection;
// application composition retains the provider registry configuration.
type SubmissionStoreOpener func(string) (*taskdir.Store, error)

// SubmissionRootObserver re-reads a root's current validated metadata and
// native identity without probes, locks or writes. Application composition
// supplies it with its configured record interpreters.
type SubmissionRootObserver func(context.Context, string) (taskdir.RootPin, error)
