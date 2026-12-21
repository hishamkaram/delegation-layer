package dispatchfailure

import (
	"errors"
	"strings"
	"testing"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
)

// A provider inspection that stopped on a failed durability proof is
// reported as uncertain, never as invalid evidence or an expired deadline,
// even when a reader joined an evidence fault, an identity mismatch or the
// deadline to the proof failure. The top-level code agrees: an unproven
// mismatch keeps the stage's code. Plain invalid evidence keeps its class.
func TestInspectionFailureClassifiesUncertainDurabilityBeforeInvalidEvidence(t *testing.T) {
	taskID := strings.Repeat("a", 32)
	for _, tc := range []struct {
		cause error
		class string
		code  string
	}{
		{errors.Join(prooferr.ErrUncertainDurability, errors.New("injected barrier failure")), "inspection_durability_uncertain", "provider_preflight_failed"},
		{errors.Join(task.ErrEvidenceFault, prooferr.ErrUncertainDurability), "inspection_durability_uncertain", "provider_preflight_failed"},
		{errors.Join(taskfault.ErrIdentityMismatch, prooferr.ErrUncertainDurability), "inspection_durability_uncertain", "provider_preflight_failed"},
		{errors.Join(inspectioncontract.ErrAdmissionExpired, prooferr.ErrUncertainDurability), "inspection_durability_uncertain", "provider_preflight_failed"},
		{task.ErrEvidenceFault, "inspection_evidence_invalid", "provider_preflight_failed"},
		{taskfault.ErrIdentityMismatch, "inspection_evidence_invalid", "task_identity_mismatch"},
	} {
		err := admissionfailure.WithStage("inspect-provider", admissionfailure.WithInspectionFailureContext(tc.cause, taskID, time.Now().Add(time.Minute)))
		failure := Classify(err, "not_created")
		if failure.Inspection == nil || failure.Inspection.Class != tc.class || failure.Code != tc.code {
			t.Fatalf("inspection failure over %v = code %s %+v, want code %s class %s", tc.cause, failure.Code, failure.Inspection, tc.code, tc.class)
		}
	}
}

// A refusal joined to a failed durability proof names no refusal: the witness
// behind a request conflict, identity mismatch, released workspace or
// migration verdict was not proven, so the stage code reports the failure and
// a retry repeats the proof. The same causes alone keep their refusal codes.
func TestDispatchFailureNamesNoRefusalOverAFailedProof(t *testing.T) {
	proofFailure := errors.Join(prooferr.ErrUncertainDurability, errors.New("injected barrier failure"))
	for _, tc := range []struct {
		cause error
		code  string
	}{
		{task.ErrRequestConflict, "task_request_conflict"},
		{taskfault.ErrIdentityMismatch, "task_identity_mismatch"},
		{workspace.ErrReleased, "workspace_released"},
		{gitrepocontract.ErrIdentityMismatch, "workspace_identity_changed"},
		{queueprotocol.ErrPrivateSupervisorMigrationRequired, "supervisor_upgrade_required"},
		{grouprecord.ErrGroupMigrationBusy, "supervisor_migration_blocked"},
	} {
		if failure := Classify(admissionfailure.WithStage("prepare-workspace", tc.cause), "not_created"); failure.Code != tc.code {
			t.Fatalf("proven %v = code %s, want %s", tc.cause, failure.Code, tc.code)
		}
		unproven := admissionfailure.WithStage("prepare-workspace", errors.Join(tc.cause, proofFailure))
		if failure := Classify(unproven, "not_created"); failure.Code != "workspace_preparation_failed" {
			t.Fatalf("unproven %v = code %s, want workspace_preparation_failed", tc.cause, failure.Code)
		}
	}
	teamConflict := admissionfailure.WithStage("resolve-team-member", errors.Join(task.ErrRequestConflict, proofFailure))
	if failure := Classify(teamConflict, "not_created"); failure.Code != "team_selection_invalid" && failure.Code != "team_catalog_unavailable" {
		t.Fatalf("unproven team-stage conflict = %+v, want the team failure", failure)
	}
}
