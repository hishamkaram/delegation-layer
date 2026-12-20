package settlement_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	wscapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
	releasesettlement "github.com/hishamkaram/delegation-layer/internal/workspaces/release/settlement"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	capturefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/capture"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

func TestSeededWorkspaceReleaseCaptureFailureRetainsUsableResource(t *testing.T) {
	store, resource := resourcefixture.NewFinalizeFixture(t)
	actionID := strings.Repeat("5", 32)
	subject, err := resource.RecordReleaseAction(t.Context(), releasecontract.ReleaseAction{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, ID: actionID,
		BudgetNanos: int64(17 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	err = releasesettlement.CompleteCapture(t.Context(), store, resource, wssubmission.OperationOptions{}, capturecontract.CaptureReceipt{Subject: subject, Status: "unavailable"})
	if !errors.Is(err, releasesettlement.ErrCaptureUnavailable) {
		t.Fatalf("capture failure error=%v, want capture-unavailable", err)
	}
	if _, err := resource.Release(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("release record after failed capture=%v, want absent", err)
	}
	if _, err := resource.Removed(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("removed record after failed capture=%v, want absent", err)
	}
}

func TestSeededWorkspaceReleaseRecoveryPublishesRecordAfterCanonicalCapture(t *testing.T) {
	store, resource := resourcefixture.NewFinalizeFixture(t)
	reservation := capturefixture.SeedCanonicalReleaseCapture(t, resource)
	reconcileErr := releasesettlement.ReconcileClosedCapture(t.Context(), store, resource, wssubmission.OperationOptions{Runtime: operationtest.UnavailableRuntime{}}, reservation)
	if !errors.Is(reconcileErr, operationtest.ErrUnavailable) {
		t.Fatalf("unexpected runtime preparation result: %v", reconcileErr)
	}
	if _, err := resource.Release(t.Context()); err != nil {
		t.Fatalf("release record after recovery error=%v reconcile=%v", err, reconcileErr)
	}
	if _, err := resource.Removed(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("removed record after capture-to-release recovery=%v, want absent", err)
	}
}

// Each record can be valid on its own while the closed use identifies a
// different action or disposition. Recovery may never authorize removal
// from such a chain, even with an explicit discard on file.
func TestWorkspaceReleaseRecoveryBindsClosedCapture(t *testing.T) {
	for _, conflict := range []string{"reservation", "receipt", "disposition", "matching", "without discard"} {
		t.Run(conflict, func(t *testing.T) {
			fixture := recoveryfixture.NewRecoveryFixture(t)
			subject := seedReleaseCapture(t, fixture, conflict)
			fixture.Restart(t)
			recoveryfixture.RecoveryUseOwner(t, fixture)
			requireReleaseAcknowledgement(t, fixture.Resource, conflict)
			err := wscapture.ReconcileUse(t.Context(), fixture.Store, fixture.Resource, wssubmission.OperationOptions{Runtime: operationtest.UnavailableRuntime{}})
			release, readErr := fixture.Resource.Release(t.Context())
			switch conflict {
			case "matching":
				if !errors.Is(err, operationtest.ErrUnavailable) || readErr != nil || release.OperationID != subject.ID || !release.Discard {
					t.Fatalf("matching discard failed to reach authorized removal: %+v, %v, %v", release, readErr, err)
				}
			case "without discard":
				if err != nil || !task.RecordAbsent(readErr) {
					t.Fatalf("unavailable capture without discard = %+v, %v, %v", release, readErr, err)
				}
			default:
				if !errors.Is(err, taskfault.ErrIdentityMismatch) || !task.RecordAbsent(readErr) {
					t.Fatalf("conflicting %s authorized release %+v, %v, %v", conflict, release, readErr, err)
				}
			}
		})
	}
}

func requireReleaseAcknowledgement(t *testing.T, resource *workspaceresource.Resource, conflict string) {
	t.Helper()
	authorized, ackErr := wsacknowledgement.ReleaseAcknowledged(t.Context(), resource, conflict != "without discard")
	if conflict == "matching" || conflict == "without discard" {
		if ackErr != nil || authorized != (conflict == "matching") {
			t.Errorf("valid %s acknowledgement = %t, %v", conflict, authorized, ackErr)
		}
	} else if authorized || !errors.Is(ackErr, taskfault.ErrIdentityMismatch) {
		t.Errorf("conflicting %s acknowledgement = %t, %v", conflict, authorized, ackErr)
	}
}

func TestWorkspaceReleaseRecoveryRejectsForeignOpenObligation(t *testing.T) {
	fixture := recoveryfixture.NewRecoveryFixture(t)
	subject := seedReleaseCapture(t, fixture, "open")
	fixture.Restart(t)
	recoveryfixture.RecoveryUseOwner(t, fixture)
	err := wscapture.ReconcileUse(t.Context(), fixture.Store, fixture.Resource, wssubmission.OperationOptions{Runtime: operationtest.UnavailableRuntime{}})
	if !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("foreign obligation reached capture: %v", err)
	}
	current, err := fixture.Resource.Reservation(t.Context())
	if err != nil || current.Subject == subject {
		t.Fatalf("original reservation changed: %+v, %v", current, err)
	}
}

func seedReleaseCapture(t *testing.T, fixture *recoveryfixture.RecoveryFixture, conflict string) usecontract.Subject {
	t.Helper()
	ctx, resource := t.Context(), fixture.Resource
	recordAction := func(id string) usecontract.Subject {
		t.Helper()
		subject, err := resource.RecordReleaseAction(ctx, releasecontract.ReleaseAction{
			SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, ID: id,
			Discard: conflict != "without discard", BudgetNanos: int64(time.Minute),
		})
		if err != nil {
			t.Fatal(err)
		}
		return subject
	}
	subject := recordAction(strings.Repeat("5", 32))
	reserved, captured, disposition := subject, subject, "unavailable"
	switch conflict {
	case "reservation", "open":
		reserved = recordAction(strings.Repeat("6", 32))
	case "receipt":
		captured = recordAction(strings.Repeat("6", 32))
	case "disposition":
		disposition = "captured"
	}
	reservation, err := resource.Reserve(ctx, reserved)
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordReleaseCapture(ctx, reservation, subject); err != nil {
		t.Fatal(err)
	}
	if conflict == "open" {
		return subject
	}
	receipt := capturecontract.CaptureReceipt{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: strings.Repeat("7", 32),
		Subject: captured, Status: "unavailable", ReasonCode: "capture_failed",
		TerminationSHA256: taskdigest.ComputeSHA256([]byte("termination")), WorkerWaitSHA256: taskdigest.ComputeSHA256([]byte("worker wait")),
	}
	if err = resource.RecordCaptureReceipt(ctx, receipt); err != nil {
		t.Fatal(err)
	}
	if err = resource.CloseReservation(ctx, reservation, disposition, receipt.OperationID); err != nil {
		t.Fatal(err)
	}
	return subject
}
