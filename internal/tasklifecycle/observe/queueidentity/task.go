package queueidentity

import (
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
)

func TaskIdentity(req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, specHash, metaHash string, receipt *supervisorreceipt.SupervisorReceipt) queueprotocol.Identity {
	identity := queueprotocol.Identity{RootID: req.RootID, TaskID: req.TaskID, SpecSHA256: specHash, MetaSHA256: metaHash}
	if receipt != nil {
		id := receipt.NumericTaskID
		identity.NumericTaskID = &id
	}
	return identity
}
