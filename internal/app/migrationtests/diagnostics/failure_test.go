package diagnostics

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
)

func TestSupervisorFailureReasonsPreserveCausesAndRedactPaths(t *testing.T) {
	cause := errors.Join(queueprotocol.ErrBinding, errors.New("secret /private/user/config"))
	for _, reason := range []string{"identity_conflict", "transition_pending", "published_pair_unavailable_live", "predecessor_pair_unavailable", "historical_target_not_ready", "active_work", "observation_failed", "state_unreadable"} {
		err := &recoveryfault.PrivateRecoveryError{ReasonCode: reason, Err: cause}
		failure := dispatchfailure.Classify(admissionfailure.WithStage("start-supervisor", errors.Join(queueprotocol.ErrPrivateSupervisorMigrationRequired, err)), "not_created")
		wantReason := reason
		if reason == "active_work" {
			// A saved busy reason cannot hide this independent binding fault.
			wantReason = ""
		}
		if failure.ReasonCode != wantReason {
			t.Fatalf("reason lost: %+v", failure)
		}
		public := supervisorfailure.Public("Recovery failed.", err)
		if reason == "active_work" && strings.Contains(public.Error(), "Wait for queued or running work") {
			t.Fatalf("joined binding fault borrowed busy guidance: %v", public)
		}
		if !errors.Is(public, queueprotocol.ErrBinding) || bytes.Contains([]byte(public.Error()), []byte("/private/user")) {
			t.Fatalf("cause lost or private path exposed: %v", public)
		}
	}
}

func TestMissingInstallationDoesNotSuggestSupervisorMigration(t *testing.T) {
	cause := admissionfailure.WithStage("prepare-supervisor-executables", &os.PathError{Op: "stat", Path: "/missing/private/pueued", Err: os.ErrNotExist})
	response := controlresponse.New("dispatch")
	response.TaskRecord = "not_created"
	var stdout bytes.Buffer
	if err := responsejson.WriteResponse(&stdout, "dispatch", &response, cause); err != nil {
		t.Fatal(err)
	}
	if response.Failure == nil || response.Failure.ReasonCode != "" || response.Error != failureview.Message("supervisor_setup_failed") {
		t.Fatalf("missing installation misclassified as upgrade: %+v", response)
	}
	if bytes.Contains(stdout.Bytes(), []byte("/missing/private")) || bytes.Contains(stdout.Bytes(), []byte("supervisor migrate")) {
		t.Fatalf("misleading setup response: %s", stdout.String())
	}
}
