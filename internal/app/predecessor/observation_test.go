package predecessor

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradediagnostic"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestUpgradePredecessorDispositionPreservesIndependentFaults(t *testing.T) {
	for _, test := range []struct {
		cause  error
		state  State
		reason Cause
	}{
		{nil, "observed", ""},
		{queueprotocol.ErrBinding, "failed", "operational_fault"},
		{context.Canceled, "failed", "cancelled"},
		{context.DeadlineExceeded, "failed", "deadline_exceeded"},
		{ErrUnavailable, "blocked", "predecessor_unavailable"},
		{ErrSubjectChanged, "failed", "subject_changed"},
		{pueue.ErrPrivateSupervisorMigrationBusy, "blocked", ""},
		{errors.Join(pueue.ErrPrivateSupervisorMigrationBusy, os.ErrPermission), "failed", "operational_fault"},
		{errors.Join(context.DeadlineExceeded, os.ErrPermission), "failed", "operational_fault"},
	} {
		state, reason := Disposition(test.cause)
		if state != test.state || reason != test.reason {
			t.Fatalf("cause %v disposition=%s/%s want=%s/%s", test.cause, state, reason, test.state, test.reason)
		}
	}
	assessment := supervisormaintenance.MaintenanceAssessment{Readiness: "unknown"}
	state, reason := Disposition(&supervisormaintenance.MaintenanceError{Assessment: assessment, Cause: errors.Join(pueue.ErrPrivateSupervisorMigrationBusy, os.ErrPermission)})
	if state != "failed" || reason != "operational_fault" {
		t.Fatal("maintenance wrapper hid independent fault")
	}
}

func TestUpgradePredecessorContinuityKeepsUnknownDistinctFromDrift(t *testing.T) {
	before := upgradediagnostic.PredecessorSubject{}
	after := before
	after.Diagnostic.Fault = "root_unverified"
	for _, test := range []struct {
		name  string
		cause error
		want  Cause
	}{
		{"permission", os.ErrPermission, "operational_fault"},
		{"identity with independent read fault", errors.Join(taskfault.ErrIdentityMismatch, os.ErrPermission), "operational_fault"},
		{"cancelled read", context.Canceled, "cancelled"},
		{"expired read", context.DeadlineExceeded, "deadline_exceeded"},
		{"proven identity", taskfault.ErrIdentityMismatch, "subject_changed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cause := continuityError(before, after, test.cause)
			_, reason := Disposition(cause)
			if reason != test.want || !errors.Is(cause, test.cause) {
				t.Fatalf("continuity cause changed: got=%s want=%s cause=%v", reason, test.want, cause)
			}
		})
	}
	after.Diagnostic.Fault = "operation_changed"
	cause := continuityError(before, after, upgradestate.ErrPrivateUpgradeOperation)
	if !errors.Is(cause, ErrSubjectChanged) || !errors.Is(cause, upgradestate.ErrPrivateUpgradeOperation) {
		t.Fatalf("explicit OP drift lost its proof: %v", cause)
	}
	after = before
	after.ClientExecutable = "different-retained-pair"
	if cause := continuityError(before, after, nil); !errors.Is(cause, ErrSubjectChanged) {
		t.Fatalf("successful unequal snapshot lost drift: %v", cause)
	}
}
