package resource

import (
	"testing"

	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/inventoryfixture"
)

func TestResourceValidateInventoryMatchingBindingIsReadOnly(t *testing.T) {
	fixture := inventoryfixture.Open(t, EstablishResource)
	resource := fixture.Load(t, LoadResource)
	before := fixture.Snapshot(t)
	if err := resource.ValidateInventory(t.Context()); err != nil {
		t.Fatal(err)
	}
	fixture.RequireUnchanged(t, before)
	fixture.ProbeRegistry(t)
	if _, err := journaltest.ControlRecordNames(t.Context(), resource.control); err != nil {
		t.Fatalf("reader closed borrowed resource control: %v", err)
	}
	if _, err := fixture.Store().PinRootContext(t.Context()); err != nil {
		t.Fatalf("reader closed borrowed Store: %v", err)
	}
}
