package reservation_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
	usepolicy "github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/reservation"
)

// An ownership conflict is decided from the records the transaction read, so
// it follows their proof: uncertain durability alone, with nothing written,
// while the proof fails; the conflict once it succeeds.
func TestOwnershipConflictsFollowTheirProof(t *testing.T) {
	cases := map[string]struct {
		conflict error
		seed     func(*testing.T, *wresource.Resource) func() error
		written  func(*testing.T, *wresource.Resource) error
	}{
		"released": {contract.ErrReleased, seedReleasedReservation, latestReservationWritten},
		"busy reservation": {contract.ErrBusy, seedOtherSubjectReservation, func(t *testing.T, resource *wresource.Resource) error {
			reservation, err := resource.LatestReservation(t.Context())
			if err != nil || reservation.Sequence != 1 {
				return errors.Join(errors.New("a second reservation was written"), err)
			}
			return nil
		}},
		"closed obligation": {contract.ErrBusy, seedClosedReservationObligation, func(t *testing.T, resource *wresource.Resource) error {
			if _, err := resource.CaptureObligation(t.Context(), 1); !task.RecordAbsent(err) {
				return errors.Join(errors.New("an obligation was written"), err)
			}
			return nil
		}},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			store, resource, _ := journalfixture.Open(t, wresource.EstablishResource)
			defer journalfixture.Close(t, resource)
			act := testCase.seed(t, resource)
			store.SetFaultInjector(&journaltest.RefuseProofs{Armed: true})
			err := act()
			store.SetFaultInjector(nil)
			if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, testCase.conflict) {
				t.Fatalf("conflict over a failed proof = %v; want uncertain durability alone", err)
			}
			if err = testCase.written(t, resource); err != nil {
				t.Fatal(err)
			}
			if err = act(); !errors.Is(err, testCase.conflict) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("conflict after the proof recovered = %v; want %v", err, testCase.conflict)
			}
		})
	}
}

// A closure that cannot be read is that read's fault, never a busy
// reservation.
func TestUnreadableClosureIsNotBusy(t *testing.T) {
	store, resource, request := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	reservation, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('d'), SHA256: journaltest.SHA('e')})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(store.Root, "workspaces", request.WorkspaceID, usepolicy.ClosureName(reservation.Sequence)), 0o700); err != nil {
		t.Fatal(err)
	}
	err = resource.RecordCaptureObligation(t.Context(), reservation, reservation.Subject)
	if err == nil || errors.Is(err, contract.ErrBusy) || task.RecordAbsent(err) {
		t.Fatalf("obligation over an unreadable closure = %v; want its read fault without busy", err)
	}
}

func seedReleasedReservation(t *testing.T, resource *wresource.Resource) func() error {
	t.Helper()
	if err := resource.RecordRelease(t.Context(), releasecontract.ReleaseRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: journaltest.ID('o')}); err != nil {
		t.Fatal(err)
	}
	return func() error {
		_, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('d'), SHA256: journaltest.SHA('e')})
		return err
	}
}

func latestReservationWritten(t *testing.T, resource *wresource.Resource) error {
	if _, err := resource.LatestReservation(t.Context()); !task.RecordAbsent(err) {
		return errors.Join(errors.New("a reservation was written"), err)
	}
	return nil
}

func seedOtherSubjectReservation(t *testing.T, resource *wresource.Resource) func() error {
	t.Helper()
	if _, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('d'), SHA256: journaltest.SHA('e')}); err != nil {
		t.Fatal(err)
	}
	return func() error {
		_, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('f'), SHA256: journaltest.SHA('f')})
		return err
	}
}

func seedClosedReservationObligation(t *testing.T, resource *wresource.Resource) func() error {
	t.Helper()
	reservation, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('d'), SHA256: journaltest.SHA('e')})
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.CloseReservation(t.Context(), reservation, "operation-completed", ""); err != nil {
		t.Fatal(err)
	}
	return func() error { return resource.RecordCaptureObligation(t.Context(), reservation, reservation.Subject) }
}
