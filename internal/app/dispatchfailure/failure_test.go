package dispatchfailure

import (
	"errors"
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestDispatchFailureNextActionTracksTaskRecord(t *testing.T) {
	uncertainErr := errors.Join(queueprotocol.ErrUnknown, pueue.ErrSubmissionUncertain, errors.New("submission uncertain"))
	uncertain := Classify(admissionfailure.WithStage("submit-task", uncertainErr), "created")
	if uncertain.Code != "task_submission_uncertain" || uncertain.NextAction != "check_status" {
		t.Fatalf("created task did not direct the caller to status: %+v", uncertain)
	}

	unknown := Classify(admissionfailure.WithStage("create-task-record", errors.New("record write failed")), "unknown")
	if unknown.NextAction != "stop_and_report" {
		t.Fatalf("uncertain task record invited an unsafe retry: %+v", unknown)
	}
	unknownInvalid := Classify(admissionfailure.WithStage("validate-request", errors.New("bad request")), "unknown")
	if unknownInvalid.NextAction != "stop_and_report" {
		t.Fatalf("unknown task identity invited request correction: %+v", unknownInvalid)
	}

	invalid := Classify(admissionfailure.WithStage("validate-request", errors.New("bad request")), "not_created")
	if invalid.Code != "invalid_request" || invalid.NextAction != "correct_request" {
		t.Fatalf("invalid request did not direct safe correction: %+v", invalid)
	}

	unsupported := Classify(admissionfailure.WithStage("prepare-provider", providerpermission.ErrUnsupportedOption), "not_created")
	if unsupported.Code != "unsupported_option" || unsupported.NextAction != "correct_request" {
		t.Fatalf("unsupported request option did not direct safe correction: %+v", unsupported)
	}

	conflict := Classify(admissionfailure.WithStage("existing-task", task.ErrRequestConflict), "created")
	if conflict.Code != "task_request_conflict" || conflict.NextAction != "check_status" {
		t.Fatalf("existing task conflict did not require status first: %+v", conflict)
	}

	createdMigration := Classify(admissionfailure.WithStage("inspect-provider", grouprecord.ErrGroupMigrationRequired), "created")
	if createdMigration.NextAction != "check_status" || createdMigration.RecoveryCommand != "" {
		t.Fatalf("created task exposed a pre-dispatch migration command: %+v", createdMigration)
	}
}

func TestDispatchFailureCodeCoversPreparationStages(t *testing.T) {
	provider := Classify(admissionfailure.WithStage("prepare-provider", errors.New("adapter preparation failed")), "not_created")
	if provider.Code != "provider_preparation_failed" || provider.NextAction != "stop_and_report" {
		t.Fatalf("provider preparation failure was not classified: %+v", provider)
	}
	for _, stage := range []string{"validate-profile", "record-runtime-capability"} {
		failure := Classify(admissionfailure.WithStage(stage, errors.New("profile contract failed")), "not_created")
		if failure.Code != "provider_preparation_failed" || failure.NextAction != "stop_and_report" {
			t.Fatalf("%s failure was not classified as provider preparation: %+v", stage, failure)
		}
	}

	for _, stage := range []string{"prepare-supervisor-executables", "prepare-supervisor-options", "start-supervisor"} {
		supervisor := Classify(admissionfailure.WithStage(stage, queueprotocol.ErrConfiguration), "not_created")
		if supervisor.Code != "supervisor_setup_failed" || supervisor.NextAction != "stop_and_report" {
			t.Fatalf("%s failure was not classified as supervisor setup: %+v", stage, supervisor)
		}
	}

	predecessor := Classify(admissionfailure.WithStage("resolve-predecessor", errors.New("predecessor could not be resolved")), "not_created")
	if predecessor.Code != "continuation_unavailable" || predecessor.NextAction != "stop_and_report" {
		t.Fatalf("predecessor resolution failure was not classified: %+v", predecessor)
	}
}

func TestInspectionSupervisorMigrationFailuresAreActionable(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		code string
	}{
		{name: "active work", err: grouprecord.ErrGroupMigrationBusy, code: "supervisor_migration_blocked"},
		{name: "external supervisor", err: grouprecord.ErrGroupMigrationUnsupported, code: "supervisor_migration_unsupported"},
		{name: "unreadable binding", err: grouprecord.ErrGroupMigrationRequired, code: "supervisor_upgrade_required"},
	} {
		t.Run(test.name, func(t *testing.T) {
			failure := Classify(admissionfailure.WithStage("inspect-provider", test.err), "not_created")
			wantAction := "stop_and_report"
			if test.code == "supervisor_upgrade_required" {
				wantAction = "run_supervisor_migrate"
			}
			if test.code == "supervisor_migration_blocked" {
				wantAction = "wait_for_legacy_work"
			}
			if failure.Code != test.code || failure.NextAction != wantAction {
				t.Fatalf("migration failure was not classified safely: %+v", failure)
			}
			if test.code == "supervisor_upgrade_required" && failure.RecoveryCommand == "" {
				t.Fatal("upgrade failure omitted managed recovery command")
			}
			if message := failureview.Message(failure.Code); message == failureview.GenericMessage {
				t.Fatalf("migration failure code has no actionable message: %q", failure.Code)
			}
		})
	}
}

func TestPrivateSupervisorMigrationFailuresAreActionable(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		code string
	}{
		{name: "active work", err: pueue.ErrPrivateSupervisorMigrationBusy, code: "supervisor_migration_blocked"},
		{name: "upgrade required", err: queueprotocol.ErrPrivateSupervisorMigrationRequired, code: "supervisor_upgrade_required"},
	} {
		t.Run(test.name, func(t *testing.T) {
			failure := Classify(admissionfailure.WithStage("inspect-provider", test.err), "not_created")
			if failure.Code != test.code {
				t.Fatalf("private migration failure code=%q, want %q: %+v", failure.Code, test.code, failure)
			}
			if test.code == "supervisor_migration_blocked" && failure.NextAction != "wait_for_legacy_work" {
				t.Fatalf("active private work did not require waiting: %+v", failure)
			}
			if test.code == "supervisor_upgrade_required" && (failure.NextAction != "run_supervisor_migrate" || failure.RecoveryCommand == "") {
				t.Fatalf("private upgrade omitted managed recovery: %+v", failure)
			}
		})
	}
}
