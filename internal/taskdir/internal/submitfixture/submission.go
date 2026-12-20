package submitfixture

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

type permit interface {
	Record() (*tasksubmit.SubmitRecord, error)
	Consume() error
	Release() error
}

func Submit[P permit](t *testing.T, td interface {
	PreparedRecords() (*taskspec.TaskRecord, *taskmeta.MetaRecord, error)
	PrepareSubmission(supervisorref.SupervisorRef) (P, error)
},
) *tasksubmit.SubmitRecord {
	t.Helper()
	_, meta, err := td.PreparedRecords()
	testassert.Must(t, err)
	permit, err := td.PrepareSubmission(meta.SupervisorConfig)
	testassert.Must(t, err)
	record, err := permit.Record()
	testassert.Must(t, err)
	testassert.Must(t, permit.Consume())
	testassert.Must(t, permit.Release())
	return record
}

func Receipt(t *testing.T, td interface {
	ReadSubmission() (*tasksubmit.SubmitRecord, error)
	RecordSupervisorReceipt(supervisorreceipt.SupervisorReceipt) error
},
) supervisorreceipt.SupervisorReceipt {
	t.Helper()
	submit, err := td.ReadSubmission()
	testassert.Must(t, err)
	ref := submit.Supervisor
	r := supervisorreceipt.SupervisorReceipt{SchemaVersion: task.SchemaVersion, RootID: submit.RootID, TaskID: submit.TaskID, SpecSHA256: submit.SpecSHA256, MetaSHA256: submit.MetaSHA256, NumericTaskID: 7, Label: submit.Label, ConfigPath: ref.ConfigPath, ConfigDigest: ref.ConfigDigest, Endpoint: ref.Endpoint, ObservedVersion: ref.ObservedVersion, ClientExecutable: ref.ClientExecutable, ClientSHA256: ref.ClientSHA256, ResolvedConfigSHA256: ref.ResolvedConfigSHA256}
	testassert.Must(t, td.RecordSupervisorReceipt(r))
	return r
}
