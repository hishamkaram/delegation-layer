package dispatchfailure_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"
	"time"

	staging "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/selection"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	workspaceresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootrefusal"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuationfailure"
)

func TestDispatchFailureResponseHidesSupervisorDetails(t *testing.T) {
	privateDetail := "/private/user/state/.supervisor/pueue.yml"
	err := staging.WithStage("start-supervisor", errors.Join(queueprotocol.ErrConfiguration, errors.New(privateDetail)))
	failure := dispatchfailure.Classify(err, "not_created")
	response := controlresponse.New("dispatch")
	response.TaskRecord = "not_created"
	response.Error = failureview.Message(failure.Code)
	response.Failure = &failure

	var output bytes.Buffer
	if writeErr := responsejson.Write(&output, response); writeErr != nil {
		t.Fatal(writeErr)
	}
	if strings.Contains(output.String(), privateDetail) || strings.Contains(output.String(), "pueue") {
		t.Fatalf("JSON exposed supervisor diagnostics: %s", output.String())
	}
	var decoded controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.TaskRecord != "not_created" || decoded.Failure == nil ||
		decoded.Failure.Code != "supervisor_setup_failed" ||
		decoded.Failure.Stage != "start-supervisor" ||
		decoded.Failure.NextAction != "stop_and_report" {
		t.Fatalf("dispatch failure recovery contract changed: %+v", decoded)
	}
}

func TestDispatchRuntimeRestartUsesPendingRecovery(t *testing.T) {
	for _, record := range []string{"not_created", "created", "unknown"} {
		t.Run(record, func(t *testing.T) {
			cause := staging.WithStage("start-supervisor", restartstate.ErrPrivateRuntimeRestartPending)
			failure := dispatchfailure.Classify(cause, record)
			wantAction := "stop_and_report"
			switch record {
			case "not_created":
				wantAction = "retry_later"
			case "created":
				wantAction = "check_status"
			}
			if failure.Code != "retry_later" || failure.ReasonCode != "runtime_restart_pending" || failure.NextAction != wantAction || failure.RecoveryCommand != "" {
				t.Fatalf("runtime restart lost bounded recovery: %+v", failure)
			}
			if failure.Stage != "start-supervisor" {
				t.Fatalf("runtime restart lost its stage: %+v", failure)
			}
		})
	}
}

func TestDispatchRuntimeRestartDoesNotHideIndependentFault(t *testing.T) {
	cause := staging.WithStage("start-supervisor", errors.Join(restartstate.ErrPrivateRuntimeRestartPending, errors.New("independent store failure")))
	failure := dispatchfailure.Classify(cause, "not_created")
	if failure.Code != "supervisor_setup_failed" || failure.NextAction != "stop_and_report" || failure.RecoveryCommand != "" {
		t.Fatalf("mixed runtime fault became an automatic retry or migration: %+v", failure)
	}
}

func TestDispatchRuntimeRestartRedactsWrappedPrivateDetails(t *testing.T) {
	private := "/private/test-state/private-supervisor"
	cause := staging.WithStage("start-supervisor", fmt.Errorf("%s: %w", private, restartstate.ErrPrivateRuntimeRestartPending))
	failure := dispatchfailure.Classify(cause, "not_created")
	public := dispatchfailure.PublicError(failure, cause)
	if public == nil || !errors.Is(public, restartstate.ErrPrivateRuntimeRestartPending) || strings.Contains(public.Error(), private) {
		t.Fatalf("pending restart exposed private details or lost its cause: %v", public)
	}
}

func TestDispatchMixedRuntimeRestartRedactsHumanError(t *testing.T) {
	const private = "/private/test-state/failed-record.json"
	cause := staging.WithStage("start-supervisor", errors.Join(restartstate.ErrPrivateRuntimeRestartPending, fmt.Errorf("store read: %s", private)))
	response := controlresponse.New("dispatch")
	response.TaskRecord = "not_created"
	for _, command := range []string{"dispatch", "continue"} {
		public := dispatchfailure.PresentationError(command, response.TaskRecord, cause)
		if public == nil || !errors.Is(public, restartstate.ErrPrivateRuntimeRestartPending) || strings.Contains(public.Error(), private) {
			t.Errorf("%s exposed mixed restart diagnostics or lost its cause: %v", command, public)
		}
	}
}

func TestDispatchHistoricalRefusalDoesNotSuggestMigration(t *testing.T) {
	private := "/private/fixture/historical-supervisor"
	cause := &recoveryfault.PrivateRecoveryError{
		ReasonCode: "historical_target_not_ready",
		Err:        errors.Join(queueprotocol.ErrPrivateSupervisorMigrationRequired, pueue.ErrHistoricalTargetNotReady, errors.New(private)),
	}
	for _, record := range []string{"not_created", "created", "unknown"} {
		t.Run(record, func(t *testing.T) {
			response := controlresponse.New("dispatch")
			response.TaskRecord = record
			var output bytes.Buffer
			if err := responsejson.WriteResponse(&output, "dispatch", &response, staging.WithStage("start-supervisor", cause)); err != nil {
				t.Fatal(err)
			}
			var decoded controlresponse.Envelope
			if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
				t.Fatal(err)
			}
			wantAction := "stop_and_report"
			if record == "created" {
				wantAction = "check_status"
			}
			failure := decoded.Failure
			if failure == nil || failure.Code != "supervisor_upgrade_required" || failure.ReasonCode != "historical_target_not_ready" || failure.NextAction != wantAction || failure.RecoveryCommand != "" {
				t.Fatalf("historical refusal lost bounded recovery guidance: %+v", failure)
			}
			if !strings.Contains(decoded.Error, "Automatic migration of a stopped historical generation is unavailable") || strings.Contains(decoded.Error, private) || strings.Contains(decoded.Error, "supervisor migrate") {
				t.Fatalf("historical refusal omitted its limitation or exposed misleading detail: %s", decoded.Error)
			}
		})
	}
}

func TestInspectionFailureRetainsSanitizedJournalDiagnostic(t *testing.T) {
	taskID := strings.Repeat("a", 32)
	privateDetail := "/private/user/state/inspections/" + taskID
	err := staging.WithStage("inspect-provider", staging.WithInspectionFailureContext(
		errors.Join(commandstatus.ErrStatusOperational, errors.New(privateDetail)),
		taskID, time.Now().Add(time.Minute),
	))
	failure := dispatchfailure.Classify(err, "not_created")
	if failure.Inspection == nil ||
		failure.Inspection.Class != "supervisor_observation_failed" ||
		failure.Inspection.DeadlineState != "open" ||
		failure.Inspection.JournalTaskID != taskID {
		t.Fatalf("inspection diagnostic lost bounded context: %+v", failure)
	}
	response := controlresponse.New("dispatch")
	response.TaskID = taskID
	response.TaskRecord = "not_created"
	response.Failure = &failure
	response.Error = failureview.Message(failure.Code)
	var output bytes.Buffer
	if writeErr := responsejson.Write(&output, response); writeErr != nil {
		t.Fatal(writeErr)
	}
	if strings.Contains(output.String(), privateDetail) || strings.Contains(output.String(), "/private/") {
		t.Fatalf("inspection diagnostic exposed a private path: %s", output.String())
	}
}

func TestContinueResponseUsesDispatchFailureEnvelope(t *testing.T) {
	privateDetail := "/private/user/state/.supervisor/pueue.yml"
	response := controlresponse.New("continue")
	response.TaskID = "successor-task"
	response.TaskRecord = "created"
	err := staging.WithStage("submit-task", errors.Join(queueprotocol.ErrUnknown, pueue.ErrSubmissionUncertain, errors.New(privateDetail)))

	var output bytes.Buffer
	if writeErr := responsejson.WriteResponse(&output, "continue", &response, err); writeErr != nil {
		t.Fatal(writeErr)
	}
	if strings.Contains(output.String(), privateDetail) || strings.Contains(output.String(), "pueue") {
		t.Fatalf("continuation JSON exposed supervisor diagnostics: %s", output.String())
	}
	var decoded controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.TaskID != "successor-task" || decoded.TaskRecord != "created" || decoded.Failure == nil ||
		decoded.Failure.Code != "task_submission_uncertain" ||
		decoded.Failure.Stage != "submit-task" || decoded.Failure.NextAction != "check_status" {
		t.Fatalf("continuation failure omitted safe successor recovery: %+v", decoded)
	}
}

// Each cause that its owner established reaches a program as a reason code, and
// both readers as one sentence on what to change.
func TestDispatchAndContinueNameWhatStopsThem(t *testing.T) {
	_, absent := cli.LocateCLI("codex", []string{"PATH=" + t.TempDir()})
	placement := prooferr.WithClass(providercontract.ErrProfileUnavailable, fmt.Errorf("%w /home/user/.local", providercontract.ErrStateRootOverlap))
	for name, test := range map[string]struct {
		cause        error
		reason, want string
	}{
		"state root in the provider's tree": {placement, "state_placement_rejected", "Choose a --root outside every directory that the provider can write."},
		"provider CLI is not installed":     {prooferr.WithClass(providercontract.ErrProfileUnavailable, absent), "provider_executable_not_found", `The provider CLI "codex" is not on the PATH of this command.`},
		"deleted working directory":         {&config.UnreachableError{Operand: "working directory", Refusal: config.ErrInvalidCwd, Cause: syscall.ENOENT}, "cwd_unavailable", "Check the path given with --cwd; continue uses the directory of the earlier task."},
		"source closed before the copy":     {workspaceresult.NewOperationError("operation", workspaceresult.SourceCwdUnavailableReason), "cwd_unavailable", "Check the path given with --cwd; continue uses the directory of the earlier task."},
		"no provider is ready":              {fmt.Errorf("%w: codex:exec: refused", selection.ErrNoReadyProvider), "no_ready_provider", "Run delegate preflight --provider ID"},
	} {
		for _, command := range []string{"dispatch", "continue"} {
			t.Run(name+"/"+command, func(t *testing.T) {
				requireNamedCause(t, command, staging.WithStage("select-provider", test.cause), test.reason, test.want)
			})
		}
	}
}

// A named cause never hides a fault beside it.
func TestACauseBesideAnotherFaultIsNotNamed(t *testing.T) {
	errUnsupported := errors.New("unsupported profile")
	_, absent := cli.LocateCLI("codex", []string{"PATH=" + t.TempDir()})
	for name, cause := range map[string]error{
		"missing brief":     config.ErrBriefNotFound,
		"unreachable brief": &config.UnreachableError{Operand: "brief file", Refusal: config.ErrBriefUnavailable, Cause: syscall.EACCES},
		"unreachable cwd":   &config.UnreachableError{Operand: "working directory", Refusal: config.ErrInvalidCwd, Cause: syscall.ENOTDIR},
		"state placement":   prooferr.WithClass(providercontract.ErrProfileUnavailable, providercontract.ErrStateRootOverlap),
		"missing CLI":       prooferr.WithClass(providercontract.ErrProfileUnavailable, prooferr.WithClass(errUnsupported, absent)),
		"no provider ready": prooferr.WithClass(providercontract.ErrAuthenticationBlocked, fmt.Errorf("%w: codex:exec", selection.ErrNoReadyProvider)),
		"closed source":     workspaceresult.NewOperationError("operation", workspaceresult.SourceCwdUnavailableReason),
	} {
		t.Run(name, func(t *testing.T) {
			if failure := dispatchfailure.Classify(staging.WithStage("select-provider", cause), "not_created"); failure.ReasonCode == "" {
				t.Fatalf("the cause alone is not named: %+v", failure)
			}
			for _, fault := range []error{syscall.EIO, task.ErrEvidenceFault, fmt.Errorf("%w: other detail", errUnsupported), &providerpermission.UnsupportedPermissionError{Provider: "fixture:test"}} {
				if failure := dispatchfailure.Classify(staging.WithStage("select-provider", errors.Join(cause, fault)), "not_created"); failure.ReasonCode != "" {
					t.Errorf("%v hidden: %+v", fault, failure)
				}
			}
		})
	}
}

// The text always belongs to the reason code beside it, whichever owner could
// also explain the error.
func TestTheTextBelongsToItsReasonCode(t *testing.T) {
	root := rootrefusal.Directory(syscall.EACCES)
	overlap := config.ErrRootWorkspaceOverlap
	unsupported := errors.Join(selection.ErrNoReadyProvider, &providerpermission.UnsupportedPermissionError{Provider: "auto", Requested: "unrestricted", Supported: []string{"read-only"}})
	for _, test := range []struct {
		name, stage  string
		cause        error
		code, reason string
		next, want   string
	}{
		{"root", "resolve-state-root", root, "state_root_unavailable", rootrefusal.AccessDenied, "stop_and_report", "denied access to the state root"},
		{"root at the predecessor", "load-predecessor", continuationfailure.WithReason(continuationfailure.PredecessorRecordsUnavailable, root), "continuation_unavailable", "predecessor_records_unavailable", "stop_and_report", failureview.Message("continuation_unavailable")},
		{"overlap at preparation", "prepare-provider", overlap, "invalid_request", "state_placement_rejected", "correct_request", "The state root and the working directory overlap"},
		{"permission of no provider", "select-provider", unsupported, "unsupported_permission", "", "choose_supported_permission", failureview.Message("unsupported_permission")},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := controlresponse.New("continue")
			response.TaskRecord = "not_created"
			var output bytes.Buffer
			if err := responsejson.WriteResponse(&output, "continue", &response, staging.WithStage(test.stage, test.cause)); err != nil {
				t.Fatal(err)
			}
			var decoded controlresponse.Envelope
			if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
				t.Fatal(err)
			}
			if failure := decoded.Failure; failure == nil || failure.Code != test.code || failure.ReasonCode != test.reason || failure.NextAction != test.next || !strings.Contains(decoded.Error, test.want) {
				t.Fatalf("failure %+v, error %q", failure, decoded.Error)
			}
		})
	}
}

func requireNamedCause(t *testing.T, command string, err error, reason, want string) {
	t.Helper()
	response := controlresponse.New(command)
	response.TaskRecord = "not_created"
	var output bytes.Buffer
	if writeErr := responsejson.WriteResponse(&output, command, &response, err); writeErr != nil {
		t.Fatal(writeErr)
	}
	var decoded controlresponse.Envelope
	if jsonErr := json.Unmarshal(output.Bytes(), &decoded); jsonErr != nil {
		t.Fatal(jsonErr)
	}
	if decoded.Failure == nil || decoded.Failure.ReasonCode != reason || !strings.Contains(decoded.Error, want) || strings.Contains(output.String(), "/home/user") {
		t.Fatalf("answer %s", output.String())
	}
	if human := dispatchfailure.PresentationError(command, "not_created", err); !strings.Contains(human.Error(), want) || !errors.Is(human, err) {
		t.Fatalf("human answer %v", human)
	}
}

func TestContinuationFailureStagesMapToActionableCodes(t *testing.T) {
	tests := []struct {
		stage string
		code  string
	}{
		{stage: "resolve-state-root", code: "state_root_unavailable"},
		{stage: "load-predecessor", code: "continuation_unavailable"},
		{stage: "load-continuation-session", code: "continuation_unavailable"},
		{stage: "resolve-continuation-provider", code: "provider_unavailable"},
		{stage: "check-continuation-capability", code: "unsupported_continuation"},
		{stage: "validate-continuation", code: "continuation_unavailable"},
		{stage: "resolve-continuation-supervisor", code: "continuation_unavailable"},
	}
	for _, test := range tests {
		t.Run(test.stage, func(t *testing.T) {
			failure := dispatchfailure.Classify(staging.WithStage(test.stage, errors.New("private detail")), "not_created")
			if failure.Stage != test.stage || failure.Code != test.code || failure.NextAction != "stop_and_report" {
				t.Fatalf("continuation failure stage was not classified safely: %+v", failure)
			}
			if message := failureview.Message(failure.Code); message == failureview.GenericMessage {
				t.Fatalf("continuation failure code has no safe message: %q", failure.Code)
			}
		})
	}
}
