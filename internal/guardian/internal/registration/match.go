package registration

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
)

func SamePlacement(first, second *lifetimeplacement.LifetimeCustodyPlacement) bool {
	if first == nil || second == nil {
		return first == nil && second == nil
	}
	return *first == *second
}

type Run struct {
	RootID, TaskID, OwnerKind string
	Unlimited                 bool
	Deadline                  time.Time
}

func NamesScope(registration *lifetimerecord.LifetimeRegistrationRecord, ref lifetime.Ref, bootID string, run Run) bool {
	deadline := ""
	if !run.Unlimited {
		deadline = run.Deadline.UTC().Format(time.RFC3339Nano)
	}
	return registration.RootID == run.RootID &&
		registration.TaskID == run.TaskID &&
		registration.OwnerKind == run.OwnerKind &&
		registration.ScopeKind == string(ref.Kind()) &&
		registration.Assurance == string(ref.Assurance()) &&
		registration.ScopeID == ref.Identifier() &&
		registration.BootID == bootID &&
		registration.Unlimited == run.Unlimited && registration.Deadline == deadline
}
