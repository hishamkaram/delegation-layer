package requestbinding_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspace/internal/inventory"
	inventoryrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/inventory/record"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

func TestPassiveResourceRequestUsesJournalValidityWithoutCreatingRecords(t *testing.T) {
	store, resource, request := journalfixture.Open(t, wresource.EstablishResource)
	t.Cleanup(func() { journalfixture.Close(t, resource) })
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	got, err := wresource.ReadResourceRequest(t.Context(), reader, request.WorkspaceID)
	if err != nil || got != request {
		t.Fatalf("passive request=%+v, %v", got, err)
	}
	if _, err = wresource.ReadResourceRequest(t.Context(), reader, journaltest.ID('f')); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("absent workspace=%v", err)
	}
	if _, err = os.Lstat(filepath.Join(store.Root, "workspaces", journaltest.ID('f'))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("passive read created workspace: %v", err)
	}
}

func TestResourceRegistryReplayAndCollision(t *testing.T) {
	store, resource, request := journalfixture.Open(t, wresource.EstablishResource)
	t.Cleanup(func() { journalfixture.Close(t, resource) })
	if ids, err := wresource.ResourceIDs(t.Context(), store); err != nil || !slices.Equal(ids, []string{request.WorkspaceID}) {
		t.Fatalf("initial resource inventory ids=%v err=%v", ids, err)
	}

	replayRequest := request
	replayRequest.WorkspaceID = journaltest.ID('d')
	replay, err := wresource.EstablishResource(t.Context(), store, replayRequest)
	if err != nil {
		t.Fatalf("same-task replay failed: %v", err)
	}
	t.Cleanup(func() { journalfixture.Close(t, replay) })
	if replay.Request().WorkspaceID != request.WorkspaceID {
		t.Fatalf("replay adopted caller workspace %q, want registry winner %q", replay.Request().WorkspaceID, request.WorkspaceID)
	}
	changedInput := request
	changedInput.RequestSHA256 = journaltest.SHA('e')
	if _, err = wresource.EstablishResource(t.Context(), store, changedInput); !errors.Is(err, task.ErrRequestConflict) {
		t.Fatalf("same-workspace changed request error=%v, want request conflict", err)
	}

	collision := request
	collision.RequestSHA256 = journaltest.SHA('e')
	collision.WorkspaceID = journaltest.ID('f')
	if _, err = wresource.EstablishResource(t.Context(), store, collision); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("different request did not collide: %v", err)
	}
}

func TestResourceIDsRejectInvalidAndUnreadableInventoryRecords(t *testing.T) {
	store, resource, _ := journalfixture.Open(t, wresource.EstablishResource)
	journalfixture.Close(t, resource)

	registry, err := store.OpenWorkspaceRegistry(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	invalidID := journaltest.ID('g')
	additional := inventoryrecord.Record{
		SchemaVersion: task.SchemaVersion,
		RootID:        store.RootID,
		WorkspaceID:   invalidID,
		TaskID:        journaltest.ID('h'),
		RequestSHA256: journaltest.SHA('i'),
	}
	_, err = registry.Put(inventory.WorkspaceName(invalidID), additional)
	if err != nil {
		t.Fatal(err)
	}
	_, err = registry.Put(inventory.TaskName(additional.TaskID), additional)
	if err != nil {
		t.Fatal(err)
	}
	orphan := inventoryrecord.Record{
		SchemaVersion: task.SchemaVersion,
		RootID:        store.RootID,
		WorkspaceID:   journaltest.ID('k'),
		TaskID:        journaltest.ID('l'),
		RequestSHA256: journaltest.SHA('m'),
	}
	if _, err = registry.Put(inventory.TaskName(orphan.TaskID), orphan); err != nil {
		t.Fatal(err)
	}
	if err = registry.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = wresource.ResourceIDs(t.Context(), store); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("orphan inventory was not rejected: %v", err)
	}
	registry, err = store.OpenWorkspaceRegistry(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.Put(inventory.WorkspaceName(orphan.WorkspaceID), orphan); err != nil {
		t.Fatal(err)
	}
	if err = registry.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = wresource.ResourceIDs(t.Context(), store); err != nil {
		t.Fatalf("matching inventory was rejected after adding valid records: %v", err)
	}

	badName := inventory.WorkspaceName(journaltest.ID('j'))
	if err = os.WriteFile(filepath.Join(store.Root, "workspace-registry", badName), []byte("{not-json}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = wresource.ResourceIDs(t.Context(), store); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unreadable inventory record was not classified as evidence: %v", err)
	}
}
