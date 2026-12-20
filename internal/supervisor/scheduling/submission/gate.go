package submission

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	scheduletoken "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling/internal/receipt"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// SubmissionGate is the shared authorization for task and auxiliary submissions.
// Work is created or staged on its answer, so an accepting gate proves the
// private records it read before returning; a refusal issues no barrier.
func SubmissionGate(stateRoot string) pueue.SubmissionGate {
	return func(_ context.Context, binding supervisorref.SupervisorRef) (pueue.SubmissionAuthorization, error) {
		if !supervisorroot.IsPrivateConfig(stateRoot, binding.ConfigPath) {
			return pueue.SubmissionAuthorization{}, nil
		}
		complete, err := submissionGenerationComplete(stateRoot, binding)
		if err != nil {
			return pueue.SubmissionAuthorization{}, err
		}
		if !complete {
			return pueue.SubmissionAuthorization{}, pueue.ErrPrivateSupervisorSubmissionIncomplete
		}
		authorization, recorded, err := scheduletoken.Read(stateRoot, binding)
		if err != nil {
			return pueue.SubmissionAuthorization{}, err
		}
		if !recorded {
			return pueue.SubmissionAuthorization{}, queueprotocol.ErrBinding
		}
		if err = pueue.AcknowledgePrivateSubmissionAuthority(stateRoot); err != nil {
			return pueue.SubmissionAuthorization{}, err
		}
		return authorization, nil
	}
}

// The published generation owns daemon provenance and completion. A verified
// installed transport may differ while controlling the same exact config and
// endpoint. The caller keeps its shared generation lease through this read and
// the separate full-runtime scheduling receipt check.
func submissionGenerationComplete(stateRoot string, runtime supervisorref.SupervisorRef) (bool, error) {
	if err := supervisorref.ValidateFreshSupervisorRef(runtime); err != nil {
		return false, prooferr.Classify(queueprotocol.ErrBinding, err)
	}
	published, found, err := bindingrecord.Read(stateRoot)
	if err != nil || !found {
		return false, err
	}
	if !supervisorref.SameSupervisorIdentity(published, runtime) {
		return false, nil
	}
	return generationhistory.Complete(stateRoot, published)
}
