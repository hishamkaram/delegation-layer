package profile

import (
	"context"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// CandidateSource supplies the configured provider factories. ForTask reports
// whether the candidate came from the historical factory. A nil metadata input
// selects the current factory; any factory error ends preparation. Each call
// receives an independent copy of the launch environment Profiles owns.
// Admission owns all validation and evidence reads after factory selection.
type CandidateSource interface {
	Current(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error)
	ForTask(taskspec.TaskRecord, *taskmeta.MetaRecord, []string) (providercandidate.ProfileCandidate, bool, error)
}

// ProfileStoreOpener retains the application's exact predicate interpretation.
// The profile workflow owns the timing and closure of every store it opens.
type ProfileStoreOpener func(context.Context, string) (*taskdir.Store, error)
