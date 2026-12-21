package resource

import (
	"errors"
	"testing"

	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

// resourceReportMethods lists the exported methods
// a report handle may run: readers, accessors, lease probes and the handle's
// own lifecycle. Every other exported method is a record writer.
var resourceReportMethods = []string{
	"AcquireUseOwner", "Anchor", "AssociatedOperation", "CaptureCandidate", "CaptureIDs", "CaptureObligation",
	"CaptureReceipt", "Checkout", "Close", "ForgetIntent", "Forgotten", "LatestReservation", "OperationIDs",
	"ReadReleaseAction", "Registration", "Release", "ReleaseAction", "ReleaseCaptureAuthorized", "Removed",
	"Reporting", "Request", "Reservation", "ReservationAt", "ReservationClosed", "ResolveAdmissionAttempt",
	"Source", "StateRoot", "TryAcquireExistingUseOwner", "TryAcquireUseOwner", "TurnBaseline", "TurnBaselines",
	"ValidateInventory",
}

// Every record writer of a resource refuses through a report handle, both a
// borrowed view and a loaded one, and leaves the journal's records unchanged.
func TestEveryResourceWriterRefusesThroughAReportHandle(t *testing.T) {
	store, resource, request := journalfixture.Open(t, EstablishResource)
	t.Cleanup(func() { journalfixture.Close(t, resource) })
	loaded, err := LoadResourceReport(t.Context(), store, request.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { journalfixture.Close(t, loaded) })
	for _, view := range []*Resource{resource.Reporting(), loaded} {
		journaltest.RequireEveryWriterRefuses(t, view, resource.control, resourceReportMethods, nil)
		if err = view.recordCaptureObligation(t.Context(), usecontract.Reservation{}, usecontract.Subject{}, nil, 1); !errors.Is(err, wrecord.ErrReportHandle) {
			t.Fatalf("capture obligation through a report handle = %v, want ErrReportHandle", err)
		}
	}
}
