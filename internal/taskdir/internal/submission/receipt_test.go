package submission_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submitfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func TestSupervisorReceiptRejectsEveryBindingChange(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*taskdir.SubmissionPermit](t, td)
	r := submitfixture.Receipt(t, td)
	original := testfiles.Read(t, filepath.Join(td.Dir, "supervisor.ref.json"))
	changes := []func(*supervisorreceipt.SupervisorReceipt){func(r *supervisorreceipt.SupervisorReceipt) { r.TaskID = strings.Repeat("c", 32) }, func(r *supervisorreceipt.SupervisorReceipt) { r.MetaSHA256 = taskdigest.ComputeSHA256(nil) }, func(r *supervisorreceipt.SupervisorReceipt) { r.SpecSHA256 = taskdigest.ComputeSHA256(nil) }, func(r *supervisorreceipt.SupervisorReceipt) { r.NumericTaskID++ }, func(r *supervisorreceipt.SupervisorReceipt) { r.Label += "x" }, func(r *supervisorreceipt.SupervisorReceipt) { r.ConfigPath += "x" }, func(r *supervisorreceipt.SupervisorReceipt) { r.ConfigDigest = taskdigest.ComputeSHA256(nil) }, func(r *supervisorreceipt.SupervisorReceipt) { r.Endpoint += "x" }, func(r *supervisorreceipt.SupervisorReceipt) { r.ObservedVersion += "x" }, func(r *supervisorreceipt.SupervisorReceipt) { r.ClientExecutable += "x" }, func(r *supervisorreceipt.SupervisorReceipt) { r.ClientSHA256 = taskdigest.ComputeSHA256(nil) }, func(r *supervisorreceipt.SupervisorReceipt) { r.DaemonExecutable += "x" }, func(r *supervisorreceipt.SupervisorReceipt) { r.DaemonSHA256 = taskdigest.ComputeSHA256(nil) }, func(r *supervisorreceipt.SupervisorReceipt) { r.ResolvedConfigSHA256 = taskdigest.ComputeSHA256(nil) }}
	for _, change := range changes {
		bad := r
		change(&bad)
		if err := td.RecordSupervisorReceipt(bad); err == nil {
			t.Fatalf("foreign receipt accepted: %+v", bad)
		}
	}
	testassert.Must(t, td.RecordSupervisorReceipt(r))
	if !bytes.Equal(original, testfiles.Read(t, filepath.Join(td.Dir, "supervisor.ref.json"))) {
		t.Fatal("receipt replaced")
	}
}
