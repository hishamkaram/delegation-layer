package supervisorreadiness

import (
	"errors"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

func TestLegacySupervisorStatusFailsClosedOnReadinessError(t *testing.T) {
	response := controlresponse.New("supervisor")
	response.SupervisorControl = &controlresponse.SupervisorControl{}

	result, code, cause, done := Legacy(
		response,

		true,
		true,
		false,
		errors.New("readiness failed"),
	)
	if !done {
		t.Fatal("readiness failure was not handled")
	}
	if code == 0 || cause == nil {
		t.Fatal("unreachable migrated supervisor was reported as healthy")
	}
	if result.SupervisorControl.State != "unavailable" ||
		result.SupervisorControl.LegacyReachability != "incompatible" ||
		result.SupervisorControl.ActiveWork != "unknown" ||
		result.SupervisorControl.NextAction != "stop_and_report" {
		t.Fatalf("readiness failure was not exposed as unavailable: %+v", result.SupervisorControl)
	}
}

func TestLegacySupervisorStatusKeepsHealthySupervisorAtNoAction(t *testing.T) {
	response := controlresponse.New("supervisor")
	response.SupervisorControl = &controlresponse.SupervisorControl{}

	result, code, cause, done := Legacy(
		response,

		false,
		true,
		true,
		nil,
	)
	if !done || code != 0 || cause != nil {
		t.Fatalf("healthy supervisor status was not complete: done=%v result=%+v", done, result)
	}
	control := result.SupervisorControl
	if control.State != "ready" || control.LegacyReachability != "ready" || control.NextAction != "none" {
		t.Fatalf("healthy supervisor status requested migration: %+v", control)
	}
}

func TestLegacySupervisorStatusReportsCompletedLegacyAfterMigration(t *testing.T) {
	response := controlresponse.New("supervisor")
	response.SupervisorControl = &controlresponse.SupervisorControl{}

	result, code, cause, done := Legacy(
		response,

		true,
		true,
		true,
		nil,
	)
	if !done || code != 0 || cause != nil {
		t.Fatalf("completed migration status was not complete: done=%v result=%+v", done, result)
	}
	control := result.SupervisorControl
	if control.State != "migrated" || control.LegacyReachability != "completed" || control.NextAction != "none" {
		t.Fatalf("completed legacy status was misreported: %+v", control)
	}
}
