package rowfixture

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	fixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type CustodyCleanupFixture struct {
	Store      *taskdir.Store
	Supervisor supervisorref.SupervisorRef
	Legacy     grouprecord.GroupRequestRecord
}

func NewCustodyCleanupFixture(t *testing.T) CustodyCleanupFixture {
	t.Helper()
	store := fixtureinspection.NewInspectionStore(t)
	client, _ := fixtureinspection.NewBlockingSupervisor(t, store.RootID)
	group := (queueprotocol.InspectionIdentity{RootID: store.RootID}).Group()
	return CustodyCleanupFixture{
		Store: store, Supervisor: client.Binding(),
		Legacy: grouprecord.GroupRequestRecord{RootID: store.RootID, Supervisor: client.Binding(), Name: group, ParallelTasks: 1},
	}
}

// UnpreparedInspection writes the same ended inspection without its
// identity-protected worker observation.
func (f CustodyCleanupFixture) UnpreparedInspection(t *testing.T, fill string, id int64, binding inspectioncontract.Binding) queuestatus.Job {
	t.Helper()
	request := fixtureinspection.NewInspectionRequest(t, f.Store)
	request.TaskID = strings.Repeat(fill, 32)
	digest := strings.Repeat("a", 64)
	binding.DefinitionRevision, binding.DefinitionSHA256 = "inspection-v1", digest
	binding.HelperExecutable, binding.HelperSHA256 = "/usr/bin/true", digest
	binding.WorkerExecutable, binding.WorkerSHA256 = "/usr/bin/true", digest
	binding.Supervisor = f.Supervisor
	openedAt := time.Unix(100, 0).UTC()
	operation, err := inspectionop.OpenOperation(f.Store, request, binding, openedAt)
	if err != nil {
		t.Fatal(err)
	}
	submission, err := operation.ClaimSubmission(openedAt.Add(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if err = submission.ConsumeInspectionSubmission(); err != nil {
		t.Fatal(err)
	}
	start, err := operation.ClaimStart(openedAt.Add(2 * time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = operation.Complete(inspectioncontract.ResultUnavailable, nil, openedAt.Add(3*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceipt(id); err != nil {
		t.Fatal(err)
	}
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}
	label := (queueprotocol.InspectionIdentity{RootID: f.Store.RootID, TaskID: request.TaskID}).Label()
	return queuestatus.Job{ID: id, Label: &label, State: queueprotocol.StateEnded, Group: f.Legacy.Name}
}

func (f CustodyCleanupFixture) InspectionDir(fill string) string {
	return filepath.Join(f.Store.Root, "inspections", strings.Repeat(fill, 32))
}
