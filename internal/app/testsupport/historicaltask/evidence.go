package historicaltask

import (
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Evidence fixes the admission facts that recovery must leave untouched.
type Evidence struct {
	Request     taskspec.TaskRecord
	Meta        metarecord.MetaRecord
	Submit      tasksubmit.SubmitRecord
	Receipt     supervisorreceipt.SupervisorReceipt
	Predecessor supervisorref.SupervisorRef
}

func (e Evidence) Require(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	request, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	submit, err := td.ReadSubmission()
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := td.ReadSupervisorReceipt()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(e.Request, *request) || !reflect.DeepEqual(e.Meta, *meta) || !reflect.DeepEqual(e.Submit, *submit) || !reflect.DeepEqual(e.Receipt, *receipt) {
		t.Fatal("historical task, meta, submit, or receipt record changed during recovery")
	}
	if meta.SupervisorConfig != e.Predecessor || submit.Supervisor != e.Predecessor || receipt.SupervisorRef() != e.Predecessor {
		t.Fatalf("durable task evidence changed supervisor binding: meta=%+v submit=%+v receipt=%+v predecessor=%+v", meta.SupervisorConfig, submit.Supervisor, receipt.SupervisorRef(), e.Predecessor)
	}
}
