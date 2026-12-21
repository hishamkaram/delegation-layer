package preparationfailure_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/preparationfailure"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	supervisordiagnostic "github.com/hishamkaram/delegation-layer/internal/supervisor/diagnostic"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func maintenancePreparationCause(activity string) *supervisormaintenance.MaintenanceError {
	cause := grouprecord.ErrGroupMigrationBusy
	if activity == "present" {
		cause = pueue.ErrPrivateSupervisorMigrationBusy
	}
	return &supervisormaintenance.MaintenanceError{
		Assessment: supervisormaintenance.MaintenanceAssessment{Readiness: "blocked", ActiveWork: activity},
		Cause:      cause,
	}
}

// This isolates the actual classification/strict-codec/reconstruction bridge.
// The app's resident transport regression separately proves native serving and
// the later real-store task diagnostic; these cases protect codec consumers.
func TestMaintenancePreparationTransportPreservesQueueReasonAuthority(t *testing.T) {
	for _, fixture := range []struct {
		name, activity, reason string
		fault, projectedFault  error
		independent            bool
	}{
		{"closure_only", "none", "", nil, nil, false},
		{"positive_queue", "present", "active_work", nil, nil, false},
		{"host_identity_fault", "none", "", taskfault.ErrIdentityMismatch, taskfault.ErrIdentityMismatch, false},
		{"host_storage_fault", "none", "", os.ErrPermission, infraprotocol.ErrOwnerRequest, true},
		{"host_cleanup_fault", "none", "", &taskdir.LifetimeOwnerCleanupError{}, infraprotocol.ErrOwnerRequest, true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			diagnostic := maintenancePreparationCause(fixture.activity)
			failure, projected := roundTripMaintenancePreparation(t, errors.Join(diagnostic, fixture.fault))
			if !errors.Is(projected, diagnostic.Cause) || failure.IndependentFault != fixture.independent {
				t.Fatalf("transport lost the exact busy leaf or independent host fault: failure=%+v error=%v", failure, projected)
			}
			if fixture.projectedFault != nil && !errors.Is(projected, fixture.projectedFault) {
				t.Fatal("host fault lost its supported identity during reconstruction")
			}
			if reason := supervisordiagnostic.FailureReason(projected); reason != fixture.reason {
				t.Errorf("transported reason=%q want=%q", reason, fixture.reason)
			}
		})
	}
}

func TestMaintenancePreparationTransportKeepsClientLocalFaults(t *testing.T) {
	for _, fixture := range []struct {
		name, reason string
		fault        error
	}{
		{"deadline", "observation_failed", context.DeadlineExceeded},
		{"canceled", "observation_failed", context.Canceled},
		{"cleanup", "", &taskdir.LifetimeOwnerCleanupError{}},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			_, projected := roundTripMaintenancePreparation(t, maintenancePreparationCause("none"))
			joined := errors.Join(projected, fixture.fault)
			if !errors.Is(joined, grouprecord.ErrGroupMigrationBusy) || !errors.Is(joined, fixture.fault) || supervisormaintenance.MaintenanceBusy(joined) {
				t.Fatalf("client-local fault was lost or normalized into maintenance busy: %v", joined)
			}
			if reason := supervisordiagnostic.FailureReason(joined); reason != fixture.reason {
				t.Errorf("client-local fault reason=%q want=%q", reason, fixture.reason)
			}
		})
	}
}

func roundTripMaintenancePreparation(t *testing.T, cause error) (infrapreparation.PreparationFailure, error) {
	t.Helper()
	failure := (infrastructurehost.Host{}).ClassifyPreparation(cause)
	outcome := infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationFault, Failure: failure}
	data, err := controlrecord.MarshalCanonical(outcome)
	if err != nil {
		t.Fatal(err)
	}
	var decoded infrapreparation.PreparationOutcome
	if err = controlrecord.DecodeStrict(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if err = decoded.Validate(); err != nil {
		t.Fatal(err)
	}
	return decoded.Failure, preparationfailure.OutcomeError(decoded)
}
