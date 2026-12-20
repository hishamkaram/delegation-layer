package supervisormigration

import (
	"errors"
	"os"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func TestManualMigrationReportUsesCanonicalPublicProjection(t *testing.T) {
	for _, fixture := range []struct {
		name  string
		state supervisorMigrationState
		err   error
		json  string
	}{
		{"not initialized", supervisorMigrationState{notInitialized: true}, nil, `{"state":"not_initialized","legacy":"not_present","active":"none"}`},
		{"external", supervisorMigrationState{externalInspectionGroup: true}, nil, `{"state":"migrated","legacy":"not_managed","active":"unknown"}`},
		{"private idle", supervisorMigrationState{noInspectionGroup: true, activeWork: "none"}, nil, `{"state":"migrated","legacy":"not_present","active":"none"}`},
		{"private active", supervisorMigrationState{noInspectionGroup: true, activeWork: "present"}, nil, `{"state":"migrated","legacy":"not_present","active":"present"}`},
		{"recovered group", supervisorMigrationState{}, nil, `{"state":"migrated","legacy":"recovered","active":"none"}`},
		{"busy without queue observation", supervisorMigrationState{}, pueue.ErrPrivateSupervisorMigrationBusy, `{"state":"unavailable","legacy":"unknown","active":"unknown"}`},
		{"IO", supervisorMigrationState{}, os.ErrPermission, `{"state":"unavailable","legacy":"unknown","active":"unknown"}`},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			result, _, resultErr := manualSupervisorMigrationResult(fixture.state, fixture.err)
			report, err := Report(result)
			if err != nil {
				t.Fatal(err)
			}
			data, err := controlrecord.MarshalCanonical(report)
			if err != nil || string(data) != fixture.json+"\n" {
				t.Fatalf("canonical public migration report changed: %s %v", data, err)
			}
			if fixture.err != nil && !errors.Is(resultErr, fixture.err) {
				t.Fatal("report projection discarded original cause")
			}
		})
	}
}

func TestManualMigrationReportSurvivesLateCleanupFault(t *testing.T) {
	result, _, resultErr := manualSupervisorMigrationResult(supervisorMigrationState{}, nil)
	if resultErr != nil {
		t.Fatal(resultErr)
	}
	report, err := Report(result)
	if err != nil {
		t.Fatal(err)
	}
	projected, projectedCode, projectedErr := Project(supervisorview.New("migrate"), report, os.ErrPermission)
	control := projected.SupervisorControl
	if projectedCode != 1 || !errors.Is(projectedErr, os.ErrPermission) || control.State != "migrated" || control.MigrationPhase != "complete" || control.NextAction != "stop_and_report" {
		t.Fatalf("CLI lost completed migration or made late cleanup retryable: %+v %v", control, projectedErr)
	}
}

func TestRoutedManualMigrationReportPreservesCanonicalProjection(t *testing.T) {
	for _, fixture := range []struct {
		name  string
		state supervisorMigrationState
		cause error
	}{
		{"not initialized", supervisorMigrationState{notInitialized: true}, nil},
		{"external group", supervisorMigrationState{externalInspectionGroup: true}, nil},
		{"private idle", supervisorMigrationState{noInspectionGroup: true, activeWork: "none"}, nil},
		{"private active", supervisorMigrationState{noInspectionGroup: true, activeWork: "present"}, nil},
		{"recovered group", supervisorMigrationState{}, nil},
		{"busy", supervisorMigrationState{}, pueue.ErrPrivateSupervisorMigrationBusy},
		{"IO", supervisorMigrationState{}, os.ErrPermission},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			canonical, canonicalCode, canonicalErr := manualSupervisorMigrationResult(fixture.state, fixture.cause)
			if fixture.cause != nil && !errors.Is(canonicalErr, fixture.cause) {
				t.Fatal("canonical projection dropped original cause")
			}
			report, err := Report(canonical)
			if err != nil {
				t.Fatal(err)
			}
			projected, projectedCode, projectedErr := Project(supervisorview.New("migrate"), report, fixture.cause)
			requireCanonicalProjection(t, canonical, projected, canonicalCode, projectedCode)
			if fixture.cause != nil && !errors.Is(projectedErr, fixture.cause) {
				t.Fatal("projection dropped original cause")
			}
		})
	}
}

func requireCanonicalProjection(t *testing.T, canonical, projected controlresponse.Envelope, canonicalCode, projectedCode int) {
	t.Helper()
	want, err := controlrecord.MarshalCanonical(canonical.SupervisorControl)
	if err != nil {
		t.Fatal(err)
	}
	got, err := controlrecord.MarshalCanonical(projected.SupervisorControl)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) || projectedCode != canonicalCode {
		t.Fatalf("routed report changed public policy: got=%s want=%s code=%d want=%d", got, want, projectedCode, canonicalCode)
	}
}
