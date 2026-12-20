package requestbinding_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspace/internal/inventory"
	inventoryrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/inventory/record"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

func TestResourceBindAdmissionReplayPreservesInitialWorkspaceBinding(t *testing.T) {
	store, resource, request := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	attachmentTask := journaltest.ID('d')
	attachmentDigest := journaltest.SHA('e')
	if err := resource.BindAdmission(t.Context(), attachmentTask, attachmentDigest); err != nil {
		t.Fatal(err)
	}
	if err := resource.BindAdmission(t.Context(), attachmentTask, attachmentDigest); err != nil {
		t.Fatalf("identical attachment replay failed: %v", err)
	}
	ids, err := wresource.ResourceIDs(t.Context(), store)
	if err != nil || !slices.Equal(ids, []string{request.WorkspaceID}) {
		t.Fatalf("resource ids=%v err=%v", ids, err)
	}
	workspaceRecord := readInventoryForTest(t, store, inventory.WorkspaceName(request.WorkspaceID))
	if workspaceRecord.TaskID != request.TaskID || workspaceRecord.RequestSHA256 != request.RequestSHA256 {
		t.Fatalf("initial workspace binding changed: %+v", workspaceRecord)
	}
	attachmentRecord := readInventoryForTest(t, store, inventory.TaskName(attachmentTask))
	if attachmentRecord.WorkspaceID != request.WorkspaceID || attachmentRecord.TaskID != attachmentTask || attachmentRecord.RequestSHA256 != attachmentDigest {
		t.Fatalf("attachment binding=%+v", attachmentRecord)
	}
}

func TestResourceBindAdmissionRejectsTaskConflictsAcrossWorkspaces(t *testing.T) {
	store, resource, request := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	attachmentTask := journaltest.ID('f')
	attachmentDigest := journaltest.SHA('a')
	if err := resource.BindAdmission(t.Context(), attachmentTask, attachmentDigest); err != nil {
		t.Fatal(err)
	}
	if err := resource.BindAdmission(t.Context(), attachmentTask, journaltest.SHA('b')); !errors.Is(err, task.ErrRequestConflict) {
		t.Fatalf("same-workspace digest conflict=%v", err)
	}
	secondRequest := request
	secondRequest.WorkspaceID = journaltest.ID('c')
	secondRequest.TaskID = journaltest.ID('g')
	second, err := wresource.EstablishResource(t.Context(), store, secondRequest)
	if err != nil {
		t.Fatal(err)
	}
	defer journalfixture.Close(t, second)
	if err = second.BindAdmission(t.Context(), attachmentTask, attachmentDigest); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("cross-workspace task conflict=%v", err)
	}
	got := readInventoryForTest(t, store, inventory.TaskName(attachmentTask))
	if got.WorkspaceID != request.WorkspaceID || got.RequestSHA256 != attachmentDigest {
		t.Fatalf("conflict overwrote task binding: %+v", got)
	}
}

func TestResourceConcurrentBindAdmissionUsesOneCanonicalStoreWinner(t *testing.T) {
	store, resource, request := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	loaded, err := wresource.LoadResource(t.Context(), store, request.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	defer journalfixture.Close(t, loaded)

	replayTask := journaltest.ID('h')
	replayDigest := journaltest.SHA('i')
	replayErrs := concurrentAdmissions(resource, loaded, replayTask, replayDigest, 8)
	for _, err = range replayErrs {
		if err != nil {
			t.Fatalf("concurrent identical admission=%v", err)
		}
	}
	for index, character := range []byte{'j', 'k', 'l', 'm'} {
		admissionErrs := concurrentAdmissions(resource, loaded, journaltest.ID(character), journaltest.SHA(byte('n'+index)), 2)
		for _, err = range admissionErrs {
			if err != nil {
				t.Fatalf("concurrent attachment %d=%v", index, err)
			}
		}
	}
	ids, err := wresource.ResourceIDs(t.Context(), store)
	if err != nil || !slices.Equal(ids, []string{request.WorkspaceID}) {
		t.Fatalf("resource ids=%v err=%v", ids, err)
	}
	if got := readInventoryForTest(t, store, inventory.WorkspaceName(request.WorkspaceID)); got.TaskID != request.TaskID {
		t.Fatalf("concurrent admissions changed initial workspace task: %+v", got)
	}
}

func concurrentAdmissions(first, second *wresource.Resource, taskID, requestSHA256 string, count int) []error {
	results := make(chan error, count)
	for index := 0; index < count; index++ {
		go func(index int) {
			resource := first
			if index%2 == 1 {
				resource = second
			}
			results <- resource.BindAdmission(context.Background(), taskID, requestSHA256)
		}(index)
	}
	errList := make([]error, 0, count)
	for index := 0; index < count; index++ {
		errList = append(errList, <-results)
	}
	return errList
}

func readInventoryForTest(t *testing.T, store *taskdir.Store, name string) inventoryrecord.Record {
	t.Helper()
	registry, err := store.OpenWorkspaceRegistry(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	var record inventoryrecord.Record
	err = registry.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		var readErr error
		record, readErr = inventoryrecord.ReadTx(tx, name, store.RootID)
		return readErr
	})
	err = errors.Join(err, registry.Close())
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func TestBindAdmissionRefusesMissingResource(t *testing.T) {
	var detached *wresource.Resource
	if err := detached.BindAdmission(t.Context(), journaltest.ID('b'), strings.Repeat("a", 64)); err == nil {
		t.Fatal("missing resource accepted an admission")
	}
}
