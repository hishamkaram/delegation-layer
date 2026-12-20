package settlementcase

import (
	"errors"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func PrepareAdmission(t *testing.T, td *taskdir.TaskDir) *metarecord.MetaRecord {
	t.Helper()
	_, meta, err := td.PreparedRecords()
	Require(t, err)
	permit, err := td.PrepareSubmission(meta.SupervisorConfig)
	Require(t, err)
	submit, err := permit.Record()
	Require(t, err)
	Require(t, errors.Join(permit.Consume(), permit.Release()))
	id := int64(7)
	observed := queueobservation.Observation{Matched: true, State: queueprotocol.StateEnded, NumericTaskID: id, Binding: submit.Supervisor, Identity: queueprotocol.Identity{RootID: submit.RootID, TaskID: submit.TaskID, SpecSHA256: submit.SpecSHA256, MetaSHA256: submit.MetaSHA256, NumericTaskID: &id}}
	receipt, err := observed.Receipt()
	Require(t, err)
	Require(t, td.RecordSupervisorReceipt(*receipt))
	return meta
}
