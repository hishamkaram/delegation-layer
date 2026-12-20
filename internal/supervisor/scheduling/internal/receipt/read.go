package receipt

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/schedulingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/schedulingreceipt"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Read(stateRoot string, binding supervisorref.SupervisorRef) (pueue.SubmissionAuthorization, bool, error) {
	if !supervisorroot.IsPrivateConfig(stateRoot, binding.ConfigPath) {
		return pueue.SubmissionAuthorization{}, false, queueprotocol.ErrConfiguration
	}
	data, found, err := schedulingrecord.Read(stateRoot)
	if err != nil || !found {
		return pueue.SubmissionAuthorization{}, false, err
	}
	authorization, recorded, err := schedulingreceipt.Decode(data, binding)
	if err != nil {
		return pueue.SubmissionAuthorization{}, false, prooferr.Classify(queueprotocol.ErrBinding, err)
	}
	return authorization, recorded, nil
}
