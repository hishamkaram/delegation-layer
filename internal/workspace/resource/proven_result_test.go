package resource

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	locationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	"github.com/hishamkaram/delegation-layer/internal/workspace/internal/inventory"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/capturefixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/gitfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
	obligationrecord "github.com/hishamkaram/delegation-layer/internal/workspace/resource/obligation"
)

// An acting reader that verified a valid existing record and then failed to
// prove it returns uncertain durability and no record; a retry repeats the
// proof, and once the proof succeeds it returns the record. The fixtures
// cover every reader that returns its value through ReadValue or LockedValue.
func TestActingReadersReturnNoRecordBesideAFailedProof(t *testing.T) {
	for fixtureName, build := range map[string]func(*testing.T) journaltest.ProvenReaders{
		"reservations": reservationReaders,
		"resource":     resourceRecordReaders,
		"release":      releaseReaders,
	} {
		t.Run(fixtureName, func(t *testing.T) {
			journaltest.RequireReadersProveTheirRecord(t, build(t))
		})
	}
}

func reservationReaders(t *testing.T) journaltest.ProvenReaders {
	t.Helper()
	store, resource, request := journalfixture.Open(t, EstablishResource)
	t.Cleanup(func() { journalfixture.Close(t, resource) })
	ctx := t.Context()
	aborted := usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: journaltest.ID('d'), SHA256: journaltest.SHA('e')}
	first, err := resource.Reserve(ctx, aborted)
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.CloseReservation(ctx, first, "aborted-not-launched", ""); err != nil {
		t.Fatal(err)
	}
	actionID := journaltest.ID('f')
	action := releasecontract.ReleaseAction{SchemaVersion: task.SchemaVersion, WorkspaceID: request.WorkspaceID, ID: actionID, BudgetNanos: int64(time.Minute)}
	subject, err := resource.RecordReleaseAction(ctx, action)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = resource.Reserve(ctx, subject); err != nil {
		t.Fatal(err)
	}
	// Opening the registry for creation barriers its directory entry before
	// the transaction runs; that barrier passes so the proof is what fails.
	const registryOpenBarriers = 1
	return journaltest.ProvenReaders{Store: store, Passing: map[string]int{"inventory replay": registryOpenBarriers}, Readers: map[string]func() (any, error){
		"Reservation":             func() (any, error) { return resource.Reservation(ctx) },
		"ReservationAt":           func() (any, error) { return resource.ReservationAt(ctx, first.Sequence) },
		"ReservationClosed":       func() (any, error) { return resource.ReservationClosed(ctx, first.Sequence) },
		"LatestReservation":       func() (any, error) { return resource.LatestReservation(ctx) },
		"Reserve replay":          func() (any, error) { return resource.Reserve(ctx, subject) },
		"RecordReleaseAction":     func() (any, error) { return resource.RecordReleaseAction(ctx, action) },
		"ReleaseAction":           func() (any, error) { return resource.ReleaseAction(ctx, subject) },
		"ReadReleaseAction":       func() (any, error) { return resource.ReadReleaseAction(ctx, actionID) },
		"inventory replay":        func() (any, error) { return inventory.Establish(ctx, store, request) },
		"ResolveAdmissionAttempt": func() (any, error) { return resource.ResolveAdmissionAttempt(ctx, first.Sequence, aborted) },
	}}
}

// resourceRecordReaders seeds a workspace with its git records, anchor,
// capture, open obligated use with a baseline and associated capture helper,
// and a completed forget.
func resourceRecordReaders(t *testing.T) journaltest.ProvenReaders {
	t.Helper()
	store, resource, request := journalfixture.Open(t, EstablishResource)
	t.Cleanup(func() { journalfixture.Close(t, resource) })
	ctx := t.Context()
	source := gitfixture.Source(t)
	gitfixture.RecordSource(t, resource, source)
	checkout := gitfixture.RecordCheckout(t, resource, source)
	gitfixture.RecordRegistration(t, resource, source, checkout)
	capturefixture.Record(t, resource, source)
	captureID := journaltest.ID('w')
	if err := resource.RecordAnchor(ctx, registrationcontract.AnchorRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: request.WorkspaceID, Path: filepath.Join(request.Container, request.WorkspaceID), Identity: locationcontract.DirectoryIdentity{Device: 1, Inode: 2}}); err != nil {
		t.Fatal(err)
	}
	subject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('d'), SHA256: journaltest.SHA('e')}
	reservation, err := resource.Reserve(ctx, subject)
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordCaptureObligation(ctx, reservation, subject); err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordTurnBaseline(ctx, capturefixture.Baseline(resource.Request().WorkspaceID, source, reservation, strings.Repeat("c", 40))); err != nil {
		t.Fatal(err)
	}
	purpose := obligationrecord.CapturePurpose(reservation.Sequence)
	helper := resourceOperationForTest(store, request, journaltest.ID('h'), contract.OperationCapture, subject)
	if _, err = resource.AssociateOperation(ctx, purpose, helper); err != nil {
		t.Fatal(err)
	}
	forget := resourceOperationForTest(store, request, journaltest.ID('c'), contract.OperationForget, journaltest.SubjectFor('d'))
	if err = resource.RecordOperation(ctx, forget); err != nil {
		t.Fatal(err)
	}
	intent := forgetcontract.ForgetIntent{
		BudgetNanos: int64(time.Minute), Deadline: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano),
		SchemaVersion: task.SchemaVersion, WorkspaceID: request.WorkspaceID, OperationID: forget.OperationID,
	}
	if err = resource.RecordForgetIntent(ctx, intent); err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordForgotten(ctx, forget.OperationID); err != nil {
		t.Fatal(err)
	}
	return journaltest.ProvenReaders{Store: store, Readers: map[string]func() (any, error){
		"Source":              func() (any, error) { return resource.Source(ctx) },
		"Checkout":            func() (any, error) { return resource.Checkout(ctx) },
		"Registration":        func() (any, error) { return resource.Registration(ctx) },
		"CaptureCandidate":    func() (any, error) { return resource.CaptureCandidate(ctx, captureID) },
		"CaptureReceipt":      func() (any, error) { return resource.CaptureReceipt(ctx, captureID) },
		"Anchor":              func() (any, error) { return resource.Anchor(ctx) },
		"CaptureObligation":   func() (any, error) { return resource.CaptureObligation(ctx, reservation.Sequence) },
		"TurnBaseline":        func() (any, error) { return resource.TurnBaseline(ctx, reservation.Sequence) },
		"AssociateOperation":  func() (any, error) { return resource.AssociateOperation(ctx, purpose, helper) },
		"AssociatedOperation": func() (any, error) { return resource.AssociatedOperation(ctx, purpose) },
		"ForgetIntent":        func() (any, error) { return resource.ForgetIntent(ctx) },
		"Forgotten":           func() (any, error) { return resource.Forgotten(ctx) },
		"readRequest": func() (any, error) {
			return readRequest(ctx, resource.control, taskdir.ProveControlReads)
		},
	}}
}

// releaseReaders seeds a released and removed workspace.
func releaseReaders(t *testing.T) journaltest.ProvenReaders {
	t.Helper()
	store, resource, request := journalfixture.Open(t, EstablishResource)
	t.Cleanup(func() { journalfixture.Close(t, resource) })
	ctx := t.Context()
	release := releasecontract.ReleaseRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: request.WorkspaceID, OperationID: journaltest.ID('o')}
	if err := resource.RecordRelease(ctx, release); err != nil {
		t.Fatal(err)
	}
	if err := resource.RecordRemoved(ctx, release.OperationID); err != nil {
		t.Fatal(err)
	}
	return journaltest.ProvenReaders{Store: store, Readers: map[string]func() (any, error){
		"Release": func() (any, error) { return resource.Release(ctx) },
		"Removed": func() (any, error) { return resource.Removed(ctx) },
	}}
}

func resourceOperationForTest(store *taskdir.Store, request registrationcontract.ResourceRequest, operationID, kind string, subject usecontract.Subject) contract.OperationRequest {
	return contract.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, OperationID: operationID,
		WorkspaceID: request.WorkspaceID, Kind: kind, Subject: subject,
		Deadline: time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano), WorkerExecutable: "/bin/worker", WorkerSHA256: journaltest.SHA('e'),
		Supervisor: supervisorref.SupervisorRef{ClientExecutable: "/fixture/pueue-client", ClientSHA256: journaltest.SHA('g'), ResolvedConfigSHA256: journaltest.SHA('h'), Endpoint: "unix:/fixture/pueue.sock", ConfigPath: "/fixture/pueue.conf", ConfigDigest: journaltest.SHA('f'), ObservedVersion: "fixture"},
	}
}
