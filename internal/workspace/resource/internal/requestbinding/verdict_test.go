package requestbinding_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/workspace/internal/inventory"
	inventoryrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/inventory/record"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/inventoryfixture"
)

// An inventory whose workspace record, or whose task record, names another
// workspace is inconsistent only once the registry transaction proved it.
func TestInventoryPairVerdictFollowsItsProof(t *testing.T) {
	for _, shape := range []string{"task record", "workspace record"} {
		for _, reader := range []string{"BindAdmission", "ValidateInventory"} {
			t.Run(shape+"/"+reader, func(t *testing.T) { checkInventoryPairVerdict(t, shape, reader) })
		}
	}
}

func checkInventoryPairVerdict(t *testing.T, shape, reader string) {
	t.Helper()
	fixture := inventoryfixture.Open(t, wresource.EstablishResource)
	resource := fixture.Resource()
	request := resource.Request()
	changed := inventoryrecord.Record{SchemaVersion: task.SchemaVersion, RootID: request.RootID, WorkspaceID: journaltest.ID('d'), TaskID: request.TaskID, RequestSHA256: request.RequestSHA256}
	data, err := controlrecord.MarshalCanonical(changed)
	if err != nil {
		t.Fatal(err)
	}
	name := inventory.TaskName(request.TaskID)
	if shape == "workspace record" {
		name = inventory.WorkspaceName(request.WorkspaceID)
	}
	if err = os.WriteFile(filepath.Join(fixture.Store().Root, "workspace-registry", name), data, 0o600); err != nil {
		t.Fatal(err)
	}
	call := func() error {
		if reader == "BindAdmission" {
			return resource.BindAdmission(t.Context(), request.TaskID, request.RequestSHA256)
		}
		return resource.ValidateInventory(t.Context())
	}
	fixture.Store().SetFaultInjector(&journaltest.RefuseProofs{Armed: true})
	err = call()
	fixture.Store().SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("inconsistent inventory over a failed proof = %v; want uncertain durability alone", err)
	}
	if err = call(); !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("inconsistent inventory after the proof recovered = %v; want the identity mismatch", err)
	}
}

// A resource whose stored request drifted from its inventory is inconsistent
// only once the registry transaction proved the inventory it compared.
func TestInventoryRequestDriftFollowsItsProof(t *testing.T) {
	fixture := inventoryfixture.Open(t, wresource.EstablishResource)
	changed := fixture.Resource().Request()
	changed.TaskID = journaltest.ID('d')
	data, err := controlrecord.MarshalCanonical(changed)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(fixture.Store().Root, "workspaces", changed.WorkspaceID, "request.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded := fixture.Load(t, wresource.LoadResource)
	fault := &journaltest.RefuseProofs{Armed: true}
	fixture.Store().SetFaultInjector(fault)
	err = loaded.ValidateInventory(t.Context())
	fixture.Store().SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("drifted request over a failed proof = %v; want uncertain durability alone", err)
	}
	if err = loaded.ValidateInventory(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("drifted request after the proof recovered = %v; want the identity mismatch", err)
	}
}
