package restartcommand

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"

	"github.com/hishamkaram/delegation-layer/internal/app/runtimerestart"

	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/waitcustody"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestSupervisorRuntimeRestartAcceptedPendingPreservesCause(t *testing.T) {
	from := infrarestart.RuntimeRestartReference{RootID: strings.Repeat("a", 32), Startup: infrastartup.StartupReference{
		Sequence: 1, Epoch: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64),
	}}
	report := infrarestart.RuntimeRestartReport{From: from.Startup, Phase: infrarestart.RuntimeRestartShutdownPending}
	for _, observation := range []error{context.DeadlineExceeded, context.Canceled, queueprotocol.ErrInFlight} {
		t.Run(observation.Error(), func(t *testing.T) {
			const private = "/private/pending-observation"
			cause := errors.Join(fmt.Errorf("%s: %w", private, restartstate.ErrPrivateRuntimeRestartPending), infraprotocol.ErrOwnerPending, observation)
			token, err := infrarestart.FormatRuntimeRestartReference(from)
			if err != nil {
				t.Fatal(err)
			}
			response := supervisorview.New("restart")
			response.SupervisorControl.RuntimeRestart = &runtimerestart.Response{FromStartup: token}
			result, exitCode, resultErr := Finish(response, from, report, cause)
			if exitCode != 3 || result.SupervisorControl.State != "pending" || result.SupervisorControl.NextAction != "repeat_same_restart" || result.SupervisorControl.RuntimeRestart.FromStartup != token {
				t.Fatalf("accepted pending became a fault or changed its original operation: exit%d %+v", exitCode, result.SupervisorControl)
			}
			if resultErr == nil || !errors.Is(resultErr, observation) || !errors.Is(resultErr, restartstate.ErrPrivateRuntimeRestartPending) || strings.Contains(resultErr.Error(), private) {
				t.Fatalf("pending presentation discarded its cause or exposed a private path: %v", resultErr)
			}
		})
	}
}

func TestSupervisorRuntimeRestartReasonSurvivesPublicJSON(t *testing.T) {
	from := infrarestart.RuntimeRestartReference{RootID: strings.Repeat("a", 32), Startup: infrastartup.StartupReference{
		Sequence: 1, Epoch: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64),
	}}
	report := infrarestart.RuntimeRestartReport{From: from.Startup, Phase: infrarestart.RuntimeRestartShutdownPending}
	const private = "/private/runtime-detail"
	pending := &restartstate.PrivateRuntimeRestartError{ReasonCode: "successor_owner_pending", Err: fmt.Errorf("%s: %w", private, restartstate.ErrPrivateRuntimeRestartPending)}
	for _, test := range []struct {
		name, reason string
		cause        error
		code         int
	}{
		{"bare fence", "runtime_restart_pending", restartstate.ErrPrivateRuntimeRestartPending, 3},
		{"owner pending", "successor_owner_pending", pending, 3},
		{"historical owner pending", "historical_owner_pending", &restartstate.PrivateRuntimeRestartError{ReasonCode: "historical_owner_pending", Err: errors.Join(restartstate.ErrPrivateRuntimeRestartPending)}, 3},
		{"retirement limit", "successor_retirement_limit", &restartstate.PrivateRuntimeRestartError{ReasonCode: "successor_retirement_limit", Err: queueprotocol.ErrBinding}, 1},
		{"custody unknown", "successor_wait_custody_unknown", &restartstate.PrivateRuntimeRestartError{ReasonCode: "successor_wait_custody_unknown", Err: waitcustody.ErrDaemonWaitCustody}, 1},
		{"joined permission fault", "successor_owner_pending", errors.Join(pending, os.ErrPermission), 1},
		{"retained cleanup", "successor_owner_pending", &runtimeRestartRetainedTestError{cause: pending}, 1},
		{"unvalidated detail", "runtime_restart_pending", &restartstate.PrivateRuntimeRestartError{ReasonCode: private, Err: restartstate.ErrPrivateRuntimeRestartPending}, 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := supervisorview.New("restart")
			response.SupervisorControl.RuntimeRestart = &runtimerestart.Response{}
			result, exitCode, resultErr := Finish(response, from, report, test.cause)
			if exitCode != test.code || result.SupervisorControl.ReasonCode != test.reason {
				t.Fatalf("public reason or exit policy changed: exit%d %+v", exitCode, result.SupervisorControl)
			}
			if test.code == 1 && result.SupervisorControl.NextAction != "stop_and_report" {
				t.Fatal("hard failure offered a retry")
			}
			if !errors.Is(resultErr, test.cause) {
				t.Fatal("public projection discarded the original cause")
			}
			result.SetError(resultErr)
			assertRuntimeRestartReasonJSON(t, result, test.reason, private)
		})
	}
}

// Issue #215: a restart refused because the serving resident cannot prove
// custody was untyped (state unknown, no reason). Its pure refusal, whether
// produced before contact or reconstructed from the resident's wire failure,
// must name the reason and its stop action; joined faults stay generic.
func TestSupervisorRuntimeRestartCustodyRefusalIsTyped(t *testing.T) {
	from := infrarestart.RuntimeRestartReference{RootID: strings.Repeat("a", 32), Startup: infrastartup.StartupReference{
		Sequence: 1, Epoch: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64),
	}}
	const reason = "runtime_restart_custody_unavailable"
	for _, test := range []struct {
		name  string
		cause error
		typed bool
	}{
		{"pre-contact refusal", &restartstate.PrivateRuntimeRestartError{ReasonCode: reason, Err: waitcustody.ErrDaemonWaitCustody}, true},
		{"resident wire refusal", &recoveryfault.PrivateRecoveryError{ReasonCode: reason, Err: errors.Join(waitcustody.ErrDaemonWaitCustody)}, true},
		{"resident wire fault", &recoveryfault.PrivateRecoveryError{ReasonCode: reason, Err: errors.Join(waitcustody.ErrDaemonWaitCustody, infraprotocol.ErrOwnerRequest)}, false},
		{"joined storage fault", errors.Join(&restartstate.PrivateRuntimeRestartError{ReasonCode: reason, Err: waitcustody.ErrDaemonWaitCustody}, os.ErrPermission), false},
		{"retained cleanup", &runtimeRestartRetainedTestError{cause: &restartstate.PrivateRuntimeRestartError{ReasonCode: reason, Err: waitcustody.ErrDaemonWaitCustody}}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			token, err := infrarestart.FormatRuntimeRestartReference(from)
			if err != nil {
				t.Fatal(err)
			}
			response := supervisorview.New("restart")
			response.SupervisorControl.RuntimeRestart = &runtimerestart.Response{FromStartup: token}
			result, exitCode, resultErr := Finish(response, from, infrarestart.RuntimeRestartReport{}, test.cause)
			control := result.SupervisorControl
			if exitCode != 1 || control.NextAction != "stop_and_report" || control.RuntimeRestart.FromStartup != token || !errors.Is(resultErr, test.cause) {
				t.Fatalf("custody refusal changed exit, action or original token: exit%d %+v err=%v", exitCode, control, resultErr)
			}
			if typed := control.State == "unavailable" && control.ReasonCode == reason; typed != test.typed {
				t.Fatalf("custody refusal typing=%t want %t: %+v", typed, test.typed, control)
			}
			if test.typed && !strings.Contains(resultErr.Error(), "cannot prove custody of the running daemon") {
				t.Fatalf("typed refusal lacks its operator detail: %v", resultErr)
			}
			result.SetError(resultErr)
			assertRuntimeRestartReasonJSON(t, result, control.ReasonCode, "/private/")
		})
	}
}

func assertRuntimeRestartReasonJSON(t *testing.T, response controlresponse.Envelope, reason, private string) {
	t.Helper()
	var encoded bytes.Buffer
	if err := responsejson.Write(&encoded, response); err != nil {
		t.Fatal(err)
	}
	var decoded controlresponse.Envelope
	if err := json.Unmarshal(encoded.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.SupervisorControl.ReasonCode != reason || bytes.Contains(encoded.Bytes(), []byte(private)) {
		t.Fatalf("public JSON lost the validated reason or leaked a private detail: %s", encoded.Bytes())
	}
}

type runtimeRestartRetainedTestError struct{ cause error }

func (e *runtimeRestartRetainedTestError) Error() string         { return e.cause.Error() }
func (e *runtimeRestartRetainedTestError) Unwrap() error         { return e.cause }
func (*runtimeRestartRetainedTestError) RetainsResidentCleanup() {}

type runtimeRestartRetainedStoreTestError struct{ cause error }

func (e *runtimeRestartRetainedStoreTestError) Error() string { return e.cause.Error() }
func (e *runtimeRestartRetainedStoreTestError) Unwrap() error { return e.cause }
func (*runtimeRestartRetainedStoreTestError) RetainedStore() *taskdir.Store {
	// This pure exit-policy fixture owns no real Store or external resources.
	return &taskdir.Store{}
}

type runtimeRestartAliasTestError struct{}

func (runtimeRestartAliasTestError) Error() string { return "unknown alias" }
func (runtimeRestartAliasTestError) Is(error) bool { return true }

type runtimeRestartSliceTestError []string

func (runtimeRestartSliceTestError) Error() string { return "unknown non-comparable cause" }

func TestSupervisorRuntimeRestartPendingCannotHideFaultOrCleanup(t *testing.T) {
	from := infrarestart.RuntimeRestartReference{RootID: strings.Repeat("a", 32), Startup: infrastartup.StartupReference{
		Sequence: 1, Epoch: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64),
	}}
	report := infrarestart.RuntimeRestartReport{From: from.Startup, Phase: infrarestart.RuntimeRestartShutdownPending}
	pending := errors.Join(restartstate.ErrPrivateRuntimeRestartPending, infraprotocol.ErrOwnerPending)
	for _, cause := range []error{
		errors.Join(pending, queueprotocol.ErrBinding),
		errors.Join(pending, queueprotocol.ErrUnknown),
		errors.Join(pending, errors.New("private storage fault")),
		errors.Join(pending, runtimeRestartAliasTestError{}),
		errors.Join(pending, runtimeRestartSliceTestError{"unknown"}),
		&runtimeRestartRetainedTestError{cause: pending},
		&runtimeRestartRetainedTestError{cause: supervisormaintenance.ErrRuntimeQuiescenceBusy},
		&runtimeRestartRetainedStoreTestError{cause: pending},
		&runtimeRestartRetainedStoreTestError{cause: supervisormaintenance.ErrRuntimeQuiescenceBusy},
		context.DeadlineExceeded,
	} {
		response := supervisorview.New("restart")
		response.SupervisorControl.RuntimeRestart = &runtimerestart.Response{}
		result, exitCode, resultErr := Finish(response, from, report, cause)
		if exitCode != 1 || resultErr == nil || result.SupervisorControl.NextAction != "stop_and_report" {
			t.Errorf("fault or retained cleanup became pending/retry: cause%T exit%d %+v", cause, exitCode, result.SupervisorControl)
		}
	}
}

func TestSupervisorRuntimeRestartProjectionPreservesFaults(t *testing.T) {
	from := infrarestart.RuntimeRestartReference{RootID: strings.Repeat("a", 32), Startup: infrastartup.StartupReference{
		Sequence: 1, Epoch: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64),
	}}
	for _, joined := range []bool{false, true} {
		response := supervisorview.New("restart")
		response.SupervisorControl.RuntimeRestart = &runtimerestart.Response{}
		cause := supervisormaintenance.ErrRuntimeQuiescenceBusy
		if joined {
			cause = errors.Join(cause, errors.New("private storage fault"))
		}
		result, exitCode, resultErr := Finish(response, from, infrarestart.RuntimeRestartReport{}, cause)
		if joined {
			if exitCode != 1 || resultErr == nil || result.SupervisorControl.NextAction != "stop_and_report" {
				t.Fatalf("mixed failure became safe retry: %+v", result)
			}
		} else if exitCode != 3 || result.SupervisorControl.State != "blocked" || result.SupervisorControl.NextAction != "retry_later" {
			t.Fatalf("pure quiescence refusal lost bounded classification: %+v", result)
		}
	}
}
