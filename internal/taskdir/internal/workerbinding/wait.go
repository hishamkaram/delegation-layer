package workerbinding

import (
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// Evidence is the durable evidence a native Wait binds to.
// Launches are read only without a worker identity: a workerless Wait is
// valid only over the launch set the canonical resolver accepts.
type Evidence struct {
	Registration       *lifetimerecord.LifetimeRegistrationRecord
	RegistrationDigest string
	Worker             *lifetimerecord.LifetimeWorkerRecord
	WorkerDigest       string
	Launches           []lifetimerecord.LifetimeLaunchRecord
}

func (binding Evidence) Match(record *lifetimerecord.LifetimeWorkerWaitRecord) error {
	if !lifetimerecord.LifetimeWorkerWaitMatchesRegistration(record, binding.Registration, binding.RegistrationDigest) {
		return taskfault.ErrIdentityMismatch
	}
	if binding.Worker != nil && !lifetimerecord.LifetimeWorkerWaitMatchesWorker(record, binding.Worker, binding.WorkerDigest) {
		return taskfault.ErrIdentityMismatch
	}
	return lifetimeclosure.ValidateLifetimeCompletionBinding(record, lifetimeclosure.LifetimeEvidence{Registration: binding.Registration, Worker: binding.Worker, Launches: binding.Launches})
}
