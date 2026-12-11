package supervisor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
)

func TestFailureReasonEmptyRecoveryReasonKeepsObservationClassification(t *testing.T) {
	// A valid empty resident reason is authoritative only for queue activity;
	// it cannot hide a client-local observation fault. Local domain builders
	// supply named reasons; bare legacy busy errors still infer queue activity.
	for _, c := range []struct {
		cause error
		want  string
	}{
		{pueue.ErrPrivateSupervisorMigrationBusy, ""},
		{context.DeadlineExceeded, "observation_failed"},
		{context.Canceled, "observation_failed"},
	} {
		wrapped := &pueue.PrivateRecoveryError{ReasonCode: "", Err: c.cause}
		if got := FailureReason(wrapped); got != c.want {
			t.Fatalf("empty recovery reason: got %q want %q", got, c.want)
		}
		if !errors.Is(wrapped, c.cause) {
			t.Fatal("reason selection changed error identity")
		}
	}
	if got := FailureReason(pueue.ErrPrivateSupervisorMigrationBusy); got != "active_work" {
		t.Fatalf("bare legacy busy reason=%q want active_work", got)
	}
}

func TestFailureReasonInvalidRecoveryReasonCannotSupplyQueueAuthority(t *testing.T) {
	wrapped := &pueue.PrivateRecoveryError{ReasonCode: "invalid-preparation-reason", Err: pueue.ErrPrivateSupervisorMigrationBusy}
	if got := FailureReason(wrapped); got != "active_work" || !errors.Is(wrapped, pueue.ErrPrivateSupervisorMigrationBusy) {
		t.Fatalf("invalid reason changed queue classification or cause identity: reason=%q", got)
	}
}

func TestFailureReasonRuntimeRestartDetails(t *testing.T) {
	for _, fixture := range []struct {
		reason string
		cause  error
	}{
		{"runtime_restart_pending", pueue.ErrPrivateRuntimeRestartPending},
		{"successor_owner_pending", pueue.ErrPrivateRuntimeRestartPending},
		{"successor_retirement_limit", errors.New("private retirement refusal")},
		{"successor_birth_unknown", errors.Join(pueue.ErrPrivateRuntimeRestartPending, pueue.ErrUnknown)},
		{"successor_not_ready", errors.Join(pueue.ErrPrivateRuntimeRestartPending, context.DeadlineExceeded)},
		{"successor_wait_custody_unknown", infrastructure.ErrDaemonWaitCustody},
	} {
		t.Run(fixture.reason, func(t *testing.T) {
			cause := &pueue.PrivateRuntimeRestartError{ReasonCode: fixture.reason, Err: fixture.cause}
			if got := FailureReason(cause); got != fixture.reason {
				t.Fatalf("runtime restart detail lost: got %q want %q", got, fixture.reason)
			}
			if got := FailureReason(errors.Join(cause, os.ErrPermission)); got != fixture.reason {
				t.Fatalf("joined fault erased the bounded runtime diagnostic: got %q want %q", got, fixture.reason)
			}
		})
	}
	if got := FailureReason(pueue.ErrPrivateRuntimeRestartPending); got != "runtime_restart_pending" {
		t.Fatalf("bare runtime fence reason=%q", got)
	}
}

func TestFailureReasonRuntimeRestartRejectsUnvalidatedDetails(t *testing.T) {
	for _, reason := range []string{"/private/fixture/secret", "active_work", "state_unreadable", ""} {
		cause := &pueue.PrivateRuntimeRestartError{ReasonCode: reason, Err: pueue.ErrPrivateRuntimeRestartPending}
		if got := FailureReason(cause); got != "runtime_restart_pending" {
			t.Fatalf("unvalidated runtime detail escaped its owner: input=%q got=%q", reason, got)
		}
		if got := FailureReason(errors.Join(cause, context.DeadlineExceeded)); got != "observation_failed" {
			t.Fatalf("unknown runtime detail hid an observation failure: %q", got)
		}
	}
}

func TestFailureReasonResidentReasonPrecedesRuntimeDetails(t *testing.T) {
	runtime := &pueue.PrivateRuntimeRestartError{ReasonCode: "successor_birth_unknown", Err: pueue.ErrPrivateRuntimeRestartPending}
	resident := &pueue.PrivateRecoveryError{ReasonCode: "state_unreadable", Err: pueue.ErrBinding}
	if got := FailureReason(errors.Join(resident, runtime)); got != "state_unreadable" {
		t.Fatalf("runtime detail replaced validated resident classification: %q", got)
	}
	if err := infrastructure.PreparationReason(FailureReason(runtime)).Validate(); err != nil {
		t.Fatalf("runtime reason is not representable across the preparation boundary: %v", err)
	}
}

// The relay's own deadline is its cause, so the unresolved GUI session reason
// wins over the generic observation reason a deadline would otherwise select.
func TestFailureReasonNamesUnresolvedGUISessionBirth(t *testing.T) {
	err := fmt.Errorf("%w: %w", guisession.ErrUnresolved, context.DeadlineExceeded)
	if got := FailureReason(err); got != GUISessionUnresolvedReason {
		t.Fatalf("reason %q", got)
	}
	if got := FailureReason(fmt.Errorf("%w: %w", guisession.ErrUnavailable, context.DeadlineExceeded)); got != "observation_failed" {
		t.Fatalf("unavailable relay reason %q", got)
	}
	helper := fmt.Errorf("start supervisor: %w", &guisession.EstablishmentFailedError{Reason: infrastructure.PreparationReasonStateUnreadable})
	if got := FailureReason(helper); got != string(infrastructure.PreparationReasonStateUnreadable) {
		t.Fatalf("helper-classified reason %q", got)
	}
	if got := FailureReason(&guisession.EstablishmentFailedError{}); got != GUISessionUnresolvedReason {
		t.Fatalf("unclassified helper reason %q", got)
	}
}
