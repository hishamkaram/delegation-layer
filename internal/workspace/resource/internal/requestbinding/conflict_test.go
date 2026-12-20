package requestbinding_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/workspace/internal/inventory"
	inventoryrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/inventory/record"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

// A task's inventory winner bound to a different request is a conflict only
// once the transaction that read it proved it. With the proof failing, both
// the admission bind and the inventory replay return uncertain durability and
// no conflict; once the proof succeeds, the same call is the conflict.
func TestResourceRequestConflictFollowsItsProof(t *testing.T) {
	store, resource, request := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	attachmentTask := journaltest.ID('f')
	if err := resource.BindAdmission(t.Context(), attachmentTask, journaltest.SHA('a')); err != nil {
		t.Fatal(err)
	}
	replay := request
	replay.RequestSHA256 = journaltest.SHA('b')
	// Opening the registry for creation barriers its directory entry before
	// the transaction runs; that barrier passes so the proof is what fails.
	const registryOpenBarriers = 1
	conflicts := map[string]struct {
		passing int
		call    func() error
	}{
		"BindAdmission": {call: func() error { return resource.BindAdmission(t.Context(), attachmentTask, journaltest.SHA('b')) }},
		"inventory replay": {passing: registryOpenBarriers, call: func() error {
			winner, err := inventory.Establish(t.Context(), store, replay)
			if winner != (inventoryrecord.Record{}) {
				t.Errorf("inventory replay returned winner %+v beside %v", winner, err)
			}
			return err
		}},
	}
	fault := &journaltest.RefuseProofs{}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	for name, conflict := range conflicts {
		t.Run(name, func(t *testing.T) {
			fault.Armed, fault.Pass = true, conflict.passing
			err := conflict.call()
			fault.Armed = false
			if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrRequestConflict) {
				t.Fatalf("different request over a failed proof = %v; want uncertain durability and no conflict", err)
			}
			if err = conflict.call(); !errors.Is(err, task.ErrRequestConflict) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("different request after the proof recovered = %v; want the request conflict", err)
			}
		})
	}
}
