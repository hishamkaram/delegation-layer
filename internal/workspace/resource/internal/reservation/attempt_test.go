package reservation_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

func TestAdmissionAttemptIdentityUsesImmutableReservationSequence(t *testing.T) {
	_, resource, _ := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	subject := usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: journaltest.ID('a'), SHA256: journaltest.SHA('b')}
	first, err := resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	before, err := resource.ResolveAdmissionAttempt(t.Context(), first.Sequence, subject)
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordAdmissionAborted(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	second, err := resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	after, err := resource.ResolveAdmissionAttempt(t.Context(), second.Sequence, subject)
	if err != nil {
		t.Fatal(err)
	}
	assertDistinctAdmissionAttemptCoordinates(t, before, after)
	replayed, err := resource.ResolveAdmissionAttempt(t.Context(), first.Sequence, subject)
	if err != nil || replayed != before {
		t.Fatalf("recovery changed original attempt identity: %+v %v", replayed, err)
	}
}

func assertDistinctAdmissionAttemptCoordinates(t *testing.T, before, after usecontract.AdmissionAttempt) {
	t.Helper()
	firstID, err := before.InspectionOperationID()
	if err != nil {
		t.Fatal(err)
	}
	secondID, err := after.InspectionOperationID()
	if err != nil {
		t.Fatal(err)
	}
	firstPurpose, err := before.ProvisionPurpose()
	if err != nil {
		t.Fatal(err)
	}
	secondPurpose, err := after.ProvisionPurpose()
	if err != nil {
		t.Fatal(err)
	}
	if before.TaskID != after.TaskID || before.RequestSHA256 != after.RequestSHA256 || firstID == secondID || firstPurpose == secondPurpose {
		t.Fatalf("retry reused helper identity or changed logical request: before=%+v after=%+v", before, after)
	}
}

func TestAdmissionAttemptRejectsUnboundSubjectAndNonAbortedRetry(t *testing.T) {
	_, resource, _ := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	subject := usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: journaltest.ID('a'), SHA256: journaltest.SHA('b')}
	reservation, err := resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	other := subject
	other.SHA256 = journaltest.SHA('c')
	if _, err = resource.ResolveAdmissionAttempt(t.Context(), reservation.Sequence, other); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("attempt accepted another request digest: %v", err)
	}
	if err = resource.CloseReservation(t.Context(), reservation, "operation-completed", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = resource.Reserve(t.Context(), subject); !errors.Is(err, task.ErrRequestConflict) {
		t.Fatalf("non-aborted admission authorized another attempt: %v", err)
	}
}

func TestAdmissionInspectionIdentityHasStableDomainSeparatedEncoding(t *testing.T) {
	attempt := usecontract.AdmissionAttempt{
		RootID: strings.Repeat("a", 32), WorkspaceID: strings.Repeat("b", 32),
		TaskID: strings.Repeat("c", 32), RequestSHA256: strings.Repeat("d", 64), Sequence: 1,
	}
	id, err := attempt.InspectionOperationID()
	if err != nil || id != "aa14f3ed82ed31213824332e17ab25bf" {
		t.Fatalf("canonical attempt identity changed: %q %v", id, err)
	}
}
