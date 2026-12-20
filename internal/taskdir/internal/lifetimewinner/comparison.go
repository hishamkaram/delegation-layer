package lifetimewinner

import (
	"reflect"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

// Replay compares persisted lifetime facts by value with the winner's clock.
// Registration custody and optional worker exit metadata must match by value.
func Intent(winner, candidate lifetimerecord.LifetimeIntentRecord) bool {
	candidate.CreatedAt = winner.CreatedAt
	return reflect.DeepEqual(winner, candidate)
}

func Registration(winner, candidate lifetimerecord.LifetimeRegistrationRecord) bool {
	candidate.CreatedAt = winner.CreatedAt
	return reflect.DeepEqual(winner, candidate)
}

func Worker(winner, candidate lifetimerecord.LifetimeWorkerRecord) bool {
	candidate.StartedAt = winner.StartedAt
	return reflect.DeepEqual(winner, candidate)
}

func WorkerWait(winner, candidate lifetimerecord.LifetimeWorkerWaitRecord) bool {
	candidate.ObservedAt = winner.ObservedAt
	return reflect.DeepEqual(winner, candidate)
}

func Termination(winner, candidate lifetimerecord.LifetimeTerminationRecord) bool {
	candidate.ObservedAt = winner.ObservedAt
	return reflect.DeepEqual(winner, candidate)
}

func Unlaunched(winner, candidate lifetimerecord.LifetimeUnlaunchedRecord) bool {
	candidate.ObservedAt = winner.ObservedAt
	return reflect.DeepEqual(winner, candidate)
}

func ReplayedLaunch(winner, candidate lifetimerecord.LifetimeLaunchRecord) bool {
	candidate.StartedAt = winner.StartedAt
	return reflect.DeepEqual(winner, candidate)
}

// ExactLaunch includes StartedAt. A control launch that races a publisher
// must match the reserved candidate, including its original timestamp.
func ExactLaunch(winner, candidate lifetimerecord.LifetimeLaunchRecord) bool {
	return reflect.DeepEqual(winner, candidate)
}
