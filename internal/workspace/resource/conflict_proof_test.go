package resource

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	"github.com/hishamkaram/delegation-layer/internal/workspace/internal/inventory"
	inventoryrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/inventory/record"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

// seedTaskInventoryForTest writes record as the task inventory of taskID
// without the checks of an admission, as a damaged registry would hold it.
func seedTaskInventoryForTest(t *testing.T, store *taskdir.Store, taskID string, record inventoryrecord.Record) {
	t.Helper()
	registry, err := store.OpenWorkspaceRegistry(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	err = registry.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put(inventory.TaskName(taskID), record)
		return putErr
	})
	if err = errors.Join(err, registry.Close()); err != nil {
		t.Fatal(err)
	}
}

// Every identity verdict a task inventory transaction decides from its reads
// is an identity mismatch only once that transaction proved them. With the
// proof failing, each shape returns uncertain durability and no identity
// mismatch; once the proof succeeds, the same call is the mismatch.
func TestResourceInventoryIdentityMismatchFollowsItsProof(t *testing.T) {
	store, resource, request := journalfixture.Open(t, EstablishResource)
	defer journalfixture.Close(t, resource)
	ctx := t.Context()
	// The bound attachment of resource's workspace.
	attachmentTask := journaltest.ID('f')
	if err := resource.BindAdmission(ctx, attachmentTask, journaltest.SHA('a')); err != nil {
		t.Fatal(err)
	}
	// A second workspace whose task differs from the attachment.
	secondRequest := request
	secondRequest.WorkspaceID = journaltest.ID('c')
	secondRequest.TaskID = journaltest.ID('g')
	second, err := EstablishResource(ctx, store, secondRequest)
	if err != nil {
		t.Fatal(err)
	}
	defer journalfixture.Close(t, second)
	// A task inventory whose record names another task.
	damagedTask := journaltest.ID('h')
	seedTaskInventoryForTest(t, store, damagedTask, inventoryrecord.Record{
		SchemaVersion: task.SchemaVersion, RootID: request.RootID, WorkspaceID: request.WorkspaceID,
		TaskID: journaltest.ID('i'), RequestSHA256: journaltest.SHA('a'),
	})
	damagedRequest := request
	damagedRequest.TaskID = damagedTask
	// The attachment requested for the second workspace under a new digest.
	movedRequest := secondRequest
	movedRequest.TaskID, movedRequest.RequestSHA256 = attachmentTask, journaltest.SHA('b')
	// A handle whose request no longer matches its workspace inventory.
	stale := &Resource{control: resource.control, store: store, request: request}
	stale.request.RequestSHA256 = journaltest.SHA('d')

	// Opening the registry for creation barriers its directory entry before
	// the transaction runs; that barrier passes so the proof is what fails.
	const registryOpenBarriers = 1
	establish := func(request registrationcontract.ResourceRequest) func() error {
		return func() error {
			winner, err := inventory.Establish(ctx, store, request)
			if winner != (inventoryrecord.Record{}) {
				t.Errorf("inventory replay returned winner %+v beside %v", winner, err)
			}
			return err
		}
	}
	shapes := map[string]struct {
		passing int
		call    func() error
	}{
		"bind: inventory names another task":       {call: func() error { return resource.BindAdmission(ctx, damagedTask, journaltest.SHA('a')) }},
		"replay: inventory names another task":     {passing: registryOpenBarriers, call: establish(damagedRequest)},
		"bind: task bound to another workspace":    {call: func() error { return second.BindAdmission(ctx, attachmentTask, journaltest.SHA('a')) }},
		"replay: new digest in another workspace":  {passing: registryOpenBarriers, call: establish(movedRequest)},
		"bind: handle request differs from record": {call: func() error { return stale.BindAdmission(ctx, journaltest.ID('j'), journaltest.SHA('a')) }},
	}
	fault := &journaltest.RefuseProofs{}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	for name, shape := range shapes {
		t.Run(name, func(t *testing.T) {
			fault.Armed, fault.Pass = true, shape.passing
			err := shape.call()
			fault.Armed = false
			if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) {
				t.Fatalf("identity verdict over a failed proof = %v; want uncertain durability and no identity mismatch", err)
			}
			err = shape.call()
			if !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("identity verdict after the proof recovered = %v; want the identity mismatch", err)
			}
		})
	}
}
