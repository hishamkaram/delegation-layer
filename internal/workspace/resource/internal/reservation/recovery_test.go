package reservation_test

import (
	"testing"

	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

func TestAbortedWorkspaceAdmissionCannotReviveAfterAnotherUse(t *testing.T) {
	_, resource, _ := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	subject := usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: journaltest.ID('a'), SHA256: journaltest.SHA('b')}
	reservation, err := resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordAdmissionAborted(t.Context(), reservation); err != nil {
		t.Fatal(err)
	}
	next, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectOperation, ID: journaltest.ID('c'), SHA256: journaltest.SHA('d')})
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.CloseReservation(t.Context(), next, "operation-completed", ""); err != nil {
		t.Fatal(err)
	}
	retried, err := resource.Reserve(t.Context(), subject)
	if err != nil || retried.Sequence != next.Sequence+1 {
		t.Fatalf("explicit retry did not get a new use reservation: %+v %v", retried, err)
	}
	closed, err := resource.ReservationClosed(t.Context(), reservation.Sequence)
	if err != nil || closed.Disposition != "aborted-not-launched" {
		t.Fatalf("new attempt revived the original closed reservation: %+v %v", closed, err)
	}
}
