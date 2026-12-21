package reservation_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/removal"
)

func TestResourceReservationReplayClosureAndRelease(t *testing.T) {
	store, resource, _ := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	exerciseReservationLifecycle(t, resource)
	exerciseReleaseLifecycle(t, store, resource)
}

func exerciseReservationLifecycle(t *testing.T, resource *wresource.Resource) {
	t.Helper()
	if _, err := resource.Reservation(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty reservation journal error=%v", err)
	}
	firstSubject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('k'), SHA256: journaltest.SHA('l')}
	first, err := resource.Reserve(t.Context(), firstSubject)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := resource.Reserve(t.Context(), firstSubject)
	if err != nil || replay != first {
		t.Fatalf("same-subject reservation replay=%+v err=%v want=%+v", replay, err, first)
	}
	other := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: journaltest.ID('m'), SHA256: journaltest.SHA('n')}
	if _, err = resource.Reserve(t.Context(), other); !errors.Is(err, contract.ErrBusy) {
		t.Fatalf("different active subject error=%v", err)
	}
	if err = resource.CloseReservation(t.Context(), first, "aborted-not-launched", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = resource.Reservation(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("closed reservation still active: %v", err)
	}
	closed, err := resource.ReservationClosed(t.Context(), first.Sequence)
	if err != nil || closed.Disposition != "aborted-not-launched" {
		t.Fatalf("closure=%+v err=%v", closed, err)
	}
	second, err := resource.Reserve(t.Context(), other)
	if err != nil || second.Sequence != first.Sequence+1 {
		t.Fatalf("next reservation=%+v err=%v", second, err)
	}
}

func exerciseReleaseLifecycle(t *testing.T, store *taskdir.Store, resource *wresource.Resource) {
	t.Helper()
	release := releasecontract.ReleaseRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: journaltest.ID('o')}
	if err := resource.RecordRelease(t.Context(), release); err != nil {
		t.Fatal(err)
	}
	if err := resource.RecordRelease(t.Context(), release); err != nil {
		t.Fatalf("matching release replay failed: %v", err)
	}
	if _, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: journaltest.ID('p'), SHA256: journaltest.SHA('q')}); !errors.Is(err, contract.ErrReleased) {
		t.Fatalf("release did not block reserve: %v", err)
	}
	conflict := release
	conflict.OperationID = journaltest.ID('r')
	if err := resource.RecordRelease(t.Context(), conflict); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("conflicting release was accepted: %v", err)
	}
	exerciseRemovedLifecycle(t, resource, release)
	if err := os.WriteFile(filepath.Join(store.Root, "workspaces", resource.Request().WorkspaceID, removal.ReleaseName), []byte("{not-json}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := resource.Release(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unreadable release record was not reported as evidence fault: %v", err)
	}
}

func exerciseRemovedLifecycle(t *testing.T, resource *wresource.Resource, release releasecontract.ReleaseRecord) {
	t.Helper()
	active, err := resource.Reservation(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.CloseReservation(t.Context(), active, "operation-completed", ""); err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordRemoved(t.Context(), release.OperationID); err != nil {
		t.Fatal(err)
	}
	if got, readErr := resource.Removed(t.Context()); readErr != nil || got.OperationID != release.OperationID {
		t.Fatalf("removed=%+v err=%v", got, readErr)
	}
	if err = resource.RecordRemoved(t.Context(), journaltest.ID('s')); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("conflicting removed record was accepted: %v", err)
	}
}

func TestResourceConcurrentReserveHasOneSubject(t *testing.T) {
	_, resource, _ := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	subjects := []usecontract.Subject{
		{Kind: usecontract.SubjectTask, ID: journaltest.ID('s'), SHA256: journaltest.SHA('t')},
		{Kind: usecontract.SubjectOperation, ID: journaltest.ID('u'), SHA256: journaltest.SHA('v')},
	}
	results := make(chan error, len(subjects))
	var wait sync.WaitGroup
	for _, subject := range subjects {
		subject := subject
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, err := resource.Reserve(context.Background(), subject)
			results <- err
		}()
	}
	wait.Wait()
	close(results)
	var successes, busy int
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, contract.ErrBusy):
			busy++
		default:
			t.Fatalf("unexpected concurrent reserve error: %v", err)
		}
	}
	if successes != 1 || busy != 1 {
		t.Fatalf("concurrent reserve successes=%d busy=%d", successes, busy)
	}
}
