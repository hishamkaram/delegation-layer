package requestbinding_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	inventoryrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/inventory/record"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/inventoryfixture"

	"golang.org/x/sys/unix"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/internal/inventory"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
)

func TestResourceValidateInventoryRejectsRequestTupleDrift(t *testing.T) {
	for _, kind := range []string{"task", "request-sha"} {
		t.Run(kind, func(t *testing.T) {
			fixture := inventoryfixture.Open(t, wresource.EstablishResource)
			changed := fixture.Resource().Request()
			if kind == "task" {
				changed.TaskID = journaltest.ID('d')
			} else {
				changed.RequestSHA256 = journaltest.SHA('e')
			}
			data, err := controlrecord.MarshalCanonical(changed)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(fixture.Store().Root, "workspaces", changed.WorkspaceID, "request.json")
			if err = os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			loaded := fixture.Load(t, wresource.LoadResource) // Valid canonical request shape alone is intentional.
			before := fixture.Snapshot(t)
			err = loaded.ValidateInventory(t.Context())
			if !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("same-ID request %s drift accepted: %v", kind, err)
			}
			fixture.RequireUnchanged(t, before)
			fixture.ProbeRegistry(t)
		})
	}
}

func TestResourceValidateInventoryRefusesMissingCorruptAndSymlinkState(t *testing.T) {
	for _, kind := range []string{"missing-registry", "missing-record", "corrupt", "symlink", "wrong-task-pair"} {
		t.Run(kind, func(t *testing.T) { checkInventoryReadFault(t, kind) })
	}
}

func checkInventoryReadFault(t *testing.T, kind string) {
	t.Helper()
	fixture := inventoryfixture.Open(t, wresource.EstablishResource)
	request := fixture.Resource().Request()
	registry := filepath.Join(fixture.Store().Root, "workspace-registry")
	record := filepath.Join(registry, inventory.WorkspaceName(request.WorkspaceID))
	var err error
	switch kind {
	case "missing-registry":
		err = os.Rename(registry, registry+"-retained")
	case "missing-record":
		err = os.Rename(record, record+"-retained")
	case "corrupt":
		err = os.WriteFile(record, []byte("{corrupt registry"), 0o600)
	case "symlink":
		if err = os.Rename(registry, registry+"-retained"); err == nil {
			err = os.Symlink(filepath.Base(registry)+"-retained", registry)
		}
	case "wrong-task-pair":
		changed := inventoryrecord.Record{SchemaVersion: task.SchemaVersion, RootID: request.RootID, WorkspaceID: journaltest.ID('d'), TaskID: request.TaskID, RequestSHA256: request.RequestSHA256}
		var data []byte
		data, err = controlrecord.MarshalCanonical(changed)
		if err == nil {
			err = os.WriteFile(filepath.Join(registry, inventory.TaskName(request.TaskID)), data, 0o600)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	before := fixture.Snapshot(t)
	err = fixture.Resource().ValidateInventory(t.Context())
	if err == nil || task.RecordAbsent(err) {
		t.Fatalf("broken inventory %s became success/absence: %v", kind, err)
	}
	fixture.RequireUnchanged(t, before)
}

func TestResourceValidateInventoryCanceledContextCreatesNothing(t *testing.T) {
	fixture := inventoryfixture.Open(t, wresource.EstablishResource)
	before := fixture.Snapshot(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := fixture.Resource().ValidateInventory(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("context cause lost: %v", err)
	}
	fixture.RequireUnchanged(t, before)
	fixture.ProbeRegistry(t)
}

type inventoryReadUnlockFault struct {
	faultfixture.BaseFaultInjector
	target    string
	remaining int
	fault     error
}

func (*inventoryReadUnlockFault) OnLockFileBarrier(string) error      { return nil }
func (*inventoryReadUnlockFault) OnLockParentDirBarrier(string) error { return nil }
func (f *inventoryReadUnlockFault) OnFlock(path string, operation int) error {
	if path == f.target && operation == unix.LOCK_UN && f.remaining > 0 {
		f.remaining--
		return f.fault
	}
	return nil
}

func TestResourceValidateInventoryPreservesReadAndUnlockFaults(t *testing.T) {
	fixture := inventoryfixture.Open(t, wresource.EstablishResource)
	request := fixture.Resource().Request()
	registry := filepath.Join(fixture.Store().Root, "workspace-registry")
	if err := os.Remove(filepath.Join(registry, inventory.WorkspaceName(request.WorkspaceID))); err != nil {
		t.Fatal(err)
	}
	fault := &inventoryReadUnlockFault{target: filepath.Join(registry, ".operation.lock"), remaining: 1, fault: errors.New("inventory unlock fault")}
	fixture.Store().SetFaultInjector(fault)
	defer func() { fault.remaining = 0 }()
	before := fixture.Snapshot(t)
	err := fixture.Resource().ValidateInventory(t.Context())
	if !errors.Is(err, os.ErrNotExist) || !errors.Is(err, fault.fault) || !errors.Is(err, task.ErrEvidenceFault) || task.RecordAbsent(err) {
		t.Fatalf("joined inventory read/unlock causes lost: %v", err)
	}
	fixture.RequireUnchanged(t, before)
	// The canonical terminal Close retries the failed transaction unlock; this
	// real native probe proves its existing handle was fully released afterward.
	fixture.ProbeRegistry(t)
}
