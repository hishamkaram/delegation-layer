package supervisortransition_test

import (
	"errors"
	"os"
	"testing"

	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisormigration"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisortransition"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func TestSupervisorLaterDiagnosticFaultOverridesOldBusyGuidance(t *testing.T) {
	original := pueue.ErrPrivateSupervisorMigrationBusy
	report := infrapreparation.ManualMigrationReport{State: infrapreparation.ManualMigrationBlocked, Legacy: infrapreparation.ManualMigrationLegacyUnknown, Active: infrapreparation.ManualMigrationActivePresent}
	result, _, resultErr := supervisormigration.Project(supervisorview.New("migrate"), report, original)
	response := supervisorview.New("status")
	response.SupervisorControl.ObservedAt = "2026-11-15T00:00:00Z"
	response.SupervisorControl.FirstBlocker = &supervisormaintenance.MaintenanceBlocker{Kind: "evidence", ReasonCode: "evidence_unreadable", NextAction: "stop_and_report"}
	control := result.SupervisorControl
	err := supervisortransition.FinishDiagnostic(control, resultErr, response.SupervisorControl, os.ErrPermission, original)
	if control.NextAction != "stop_and_report" || control.MigrationReadiness != "unknown" || control.DiagnosticSnapshotAt == "" || !errors.Is(err, original) || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("later fault was hidden by old busy: %+v %v", control, err)
	}
}
