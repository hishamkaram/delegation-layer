package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestSupervisorRuntimeRestartAcceptedPendingPreservesCause(t *testing.T) {
	from := infrastructure.RuntimeRestartReference{RootID: strings.Repeat("a", 32), Startup: infrastructure.StartupReference{
		Sequence: 1, Epoch: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64),
	}}
	report := infrastructure.RuntimeRestartReport{From: from.Startup, Phase: infrastructure.RuntimeRestartShutdownPending}
	for _, observation := range []error{context.DeadlineExceeded, context.Canceled, pueue.ErrInFlight} {
		t.Run(observation.Error(), func(t *testing.T) {
			const private = "/private/pending-observation"
			cause := errors.Join(fmt.Errorf("%s: %w", private, pueue.ErrPrivateRuntimeRestartPending), infrastructure.ErrOwnerPending, observation)
			token, err := infrastructure.FormatRuntimeRestartReference(from)
			if err != nil {
				t.Fatal(err)
			}
			response := newSupervisorCommandResponse("restart")
			response.SupervisorControl.RuntimeRestart = &SupervisorRuntimeRestartResponse{FromStartup: token}
			result := finishRuntimeRestart(response, from, report, cause)
			if result.code != 3 || result.response.SupervisorControl.State != "pending" || result.response.SupervisorControl.NextAction != "repeat_same_restart" || result.response.SupervisorControl.RuntimeRestart.FromStartup != token {
				t.Fatalf("accepted pending became a fault or changed its original operation: exit%d %+v", result.code, result.response.SupervisorControl)
			}
			if result.err == nil || !errors.Is(result.err, observation) || !errors.Is(result.err, pueue.ErrPrivateRuntimeRestartPending) || strings.Contains(result.err.Error(), private) {
				t.Fatalf("pending presentation discarded its cause or exposed a private path: %v", result.err)
			}
		})
	}
}

func TestSupervisorRuntimeRestartReasonSurvivesPublicJSON(t *testing.T) {
	from := infrastructure.RuntimeRestartReference{RootID: strings.Repeat("a", 32), Startup: infrastructure.StartupReference{
		Sequence: 1, Epoch: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64),
	}}
	report := infrastructure.RuntimeRestartReport{From: from.Startup, Phase: infrastructure.RuntimeRestartShutdownPending}
	const private = "/private/runtime-detail"
	pending := &pueue.PrivateRuntimeRestartError{ReasonCode: "successor_owner_pending", Err: fmt.Errorf("%s: %w", private, pueue.ErrPrivateRuntimeRestartPending)}
	for _, test := range []struct {
		name, reason string
		cause        error
		code         int
	}{
		{"bare fence", "runtime_restart_pending", pueue.ErrPrivateRuntimeRestartPending, 3},
		{"owner pending", "successor_owner_pending", pending, 3},
		{"historical owner pending", "historical_owner_pending", &pueue.PrivateRuntimeRestartError{ReasonCode: "historical_owner_pending", Err: errors.Join(pueue.ErrPrivateRuntimeRestartPending)}, 3},
		{"retirement limit", "successor_retirement_limit", &pueue.PrivateRuntimeRestartError{ReasonCode: "successor_retirement_limit", Err: pueue.ErrBinding}, 1},
		{"custody unknown", "successor_wait_custody_unknown", &pueue.PrivateRuntimeRestartError{ReasonCode: "successor_wait_custody_unknown", Err: infrastructure.ErrDaemonWaitCustody}, 1},
		{"joined permission fault", "successor_owner_pending", errors.Join(pending, os.ErrPermission), 1},
		{"retained cleanup", "successor_owner_pending", &runtimeRestartRetainedTestError{cause: pending}, 1},
		{"unvalidated detail", "runtime_restart_pending", &pueue.PrivateRuntimeRestartError{ReasonCode: private, Err: pueue.ErrPrivateRuntimeRestartPending}, 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := newSupervisorCommandResponse("restart")
			response.SupervisorControl.RuntimeRestart = &SupervisorRuntimeRestartResponse{}
			result := finishRuntimeRestart(response, from, report, test.cause)
			if result.code != test.code || result.response.SupervisorControl.ReasonCode != test.reason {
				t.Fatalf("public reason or exit policy changed: exit%d %+v", result.code, result.response.SupervisorControl)
			}
			if test.code == 1 && result.response.SupervisorControl.NextAction != "stop_and_report" {
				t.Fatal("hard failure offered a retry")
			}
			if !errors.Is(result.err, test.cause) {
				t.Fatal("public projection discarded the original cause")
			}
			result.response.setError(result.err)
			assertRuntimeRestartReasonJSON(t, result.response, test.reason, private)
		})
	}
}

// Issue #215: a restart refused because the serving resident cannot prove
// custody was untyped (state unknown, no reason). Its pure refusal, whether
// produced before contact or reconstructed from the resident's wire failure,
// must name the reason and its stop action; joined faults stay generic.
func TestSupervisorRuntimeRestartCustodyRefusalIsTyped(t *testing.T) {
	from := infrastructure.RuntimeRestartReference{RootID: strings.Repeat("a", 32), Startup: infrastructure.StartupReference{
		Sequence: 1, Epoch: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64),
	}}
	const reason = "runtime_restart_custody_unavailable"
	for _, test := range []struct {
		name  string
		cause error
		typed bool
	}{
		{"pre-contact refusal", &pueue.PrivateRuntimeRestartError{ReasonCode: reason, Err: infrastructure.ErrDaemonWaitCustody}, true},
		{"resident wire refusal", &pueue.PrivateRecoveryError{ReasonCode: reason, Err: errors.Join(infrastructure.ErrDaemonWaitCustody)}, true},
		{"resident wire fault", &pueue.PrivateRecoveryError{ReasonCode: reason, Err: errors.Join(infrastructure.ErrDaemonWaitCustody, infrastructure.ErrOwnerRequest)}, false},
		{"joined storage fault", errors.Join(&pueue.PrivateRuntimeRestartError{ReasonCode: reason, Err: infrastructure.ErrDaemonWaitCustody}, os.ErrPermission), false},
		{"retained cleanup", &runtimeRestartRetainedTestError{cause: &pueue.PrivateRuntimeRestartError{ReasonCode: reason, Err: infrastructure.ErrDaemonWaitCustody}}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			token, err := infrastructure.FormatRuntimeRestartReference(from)
			if err != nil {
				t.Fatal(err)
			}
			response := newSupervisorCommandResponse("restart")
			response.SupervisorControl.RuntimeRestart = &SupervisorRuntimeRestartResponse{FromStartup: token}
			result := finishRuntimeRestart(response, from, infrastructure.RuntimeRestartReport{}, test.cause)
			control := result.response.SupervisorControl
			if result.code != 1 || control.NextAction != "stop_and_report" || control.RuntimeRestart.FromStartup != token || !errors.Is(result.err, test.cause) {
				t.Fatalf("custody refusal changed exit, action or original token: exit%d %+v err=%v", result.code, control, result.err)
			}
			if typed := control.State == "unavailable" && control.ReasonCode == reason; typed != test.typed {
				t.Fatalf("custody refusal typing=%t want %t: %+v", typed, test.typed, control)
			}
			if test.typed && !strings.Contains(result.err.Error(), "cannot prove custody of the running daemon") {
				t.Fatalf("typed refusal lacks its operator detail: %v", result.err)
			}
			result.response.setError(result.err)
			assertRuntimeRestartReasonJSON(t, result.response, control.ReasonCode, "/private/")
		})
	}
}

func assertRuntimeRestartReasonJSON(t *testing.T, response Response, reason, private string) {
	t.Helper()
	var encoded bytes.Buffer
	if err := writeJSON(&encoded, response); err != nil {
		t.Fatal(err)
	}
	var decoded Response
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
	from := infrastructure.RuntimeRestartReference{RootID: strings.Repeat("a", 32), Startup: infrastructure.StartupReference{
		Sequence: 1, Epoch: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64),
	}}
	report := infrastructure.RuntimeRestartReport{From: from.Startup, Phase: infrastructure.RuntimeRestartShutdownPending}
	pending := errors.Join(pueue.ErrPrivateRuntimeRestartPending, infrastructure.ErrOwnerPending)
	for _, cause := range []error{
		errors.Join(pending, pueue.ErrBinding),
		errors.Join(pending, pueue.ErrUnknown),
		errors.Join(pending, errors.New("private storage fault")),
		errors.Join(pending, runtimeRestartAliasTestError{}),
		errors.Join(pending, runtimeRestartSliceTestError{"unknown"}),
		&runtimeRestartRetainedTestError{cause: pending},
		&runtimeRestartRetainedTestError{cause: supervisor.ErrRuntimeQuiescenceBusy},
		&runtimeRestartRetainedStoreTestError{cause: pending},
		&runtimeRestartRetainedStoreTestError{cause: supervisor.ErrRuntimeQuiescenceBusy},
		context.DeadlineExceeded,
	} {
		response := newSupervisorCommandResponse("restart")
		response.SupervisorControl.RuntimeRestart = &SupervisorRuntimeRestartResponse{}
		result := finishRuntimeRestart(response, from, report, cause)
		if result.code != 1 || result.err == nil || result.response.SupervisorControl.NextAction != "stop_and_report" {
			t.Errorf("fault or retained cleanup became pending/retry: cause%T exit%d %+v", cause, result.code, result.response.SupervisorControl)
		}
	}
}

func TestSupervisorRuntimeRestartPendingPreflightKeepsOriginalIntent(t *testing.T) {
	for _, custody := range []infrastructure.RuntimeRestartCustody{
		infrastructure.RuntimeRestartCustodyAvailable,
		infrastructure.RuntimeRestartCustodyUnavailable,
		infrastructure.RuntimeRestartCustodyUnknown,
	} {
		if got := runtimeRestartPreflightNextAction(custody, true); got != "repeat_original_restart" {
			t.Errorf("pending %s offered a new startup token: %s", custody, got)
		}
	}
	if got := runtimeRestartPreflightNextAction(infrastructure.RuntimeRestartCustodyAvailable, false); got != "explicit_restart" {
		t.Fatalf("unfenced custody lost explicit operator action: %s", got)
	}
	if got := runtimeRestartPreflightNextAction(infrastructure.RuntimeRestartCustodyUnknown, false); got != "stop_and_report" {
		t.Fatalf("unknown custody offered restart: %s", got)
	}
}

func TestSupervisorRuntimeRestartPreflightNamesOnlyFreshCustodyRefusal(t *testing.T) {
	reason := string(infrastructure.PreparationReasonRuntimeRestartCustodyUnavailable)
	for _, test := range []struct {
		custody infrastructure.RuntimeRestartCustody
		pending bool
		want    string
	}{
		{infrastructure.RuntimeRestartCustodyUnavailable, false, reason},
		{infrastructure.RuntimeRestartCustodyUnavailable, true, ""},
		{infrastructure.RuntimeRestartCustodyAvailable, false, ""},
		{infrastructure.RuntimeRestartCustodyUnknown, false, ""},
	} {
		if got := runtimeRestartPreflightReason(test.custody, test.pending); got != test.want {
			t.Errorf("preflight reason for %s pending=%t = %q, want %q", test.custody, test.pending, got, test.want)
		}
	}
}

func TestSupervisorRuntimeRestartCommandsNeverInitializeMissingRoot(t *testing.T) {
	for _, action := range []string{"restart", "preflight"} {
		t.Run(action, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "missing")
			args := []string{"supervisor", "status", "--runtime-restart", "--root", root, "--json"}
			if action == "restart" {
				token := "v1:" + strings.Repeat("a", 32) + ":1:" + strings.Repeat("b", 32) + ":" + strings.Repeat("c", 64)
				args = []string{"supervisor", "restart", "--from-startup", token, "--root", root, "--json"}
			}
			var stdout, stderr bytes.Buffer
			code := Run(args, &stdout, &stderr, Dependencies{})
			var response Response
			if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
				t.Fatalf("invalid command response: code%d stderr%q: %v", code, stderr.String(), err)
			}
			if code != 1 || response.SupervisorControl == nil || response.SupervisorControl.State == "restarted" {
				t.Fatalf("missing root became a completed restart: code%d %+v", code, response)
			}
			if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("restart observation initialized state: %v", err)
			}
			if strings.Contains(response.Error, root) || strings.Contains(stderr.String(), root) {
				t.Fatal("restart command disclosed its private root")
			}
		})
	}
}

func TestSupervisorRuntimeRestartProjectionPreservesFaults(t *testing.T) {
	from := infrastructure.RuntimeRestartReference{RootID: strings.Repeat("a", 32), Startup: infrastructure.StartupReference{
		Sequence: 1, Epoch: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64),
	}}
	for _, joined := range []bool{false, true} {
		response := newSupervisorCommandResponse("restart")
		response.SupervisorControl.RuntimeRestart = &SupervisorRuntimeRestartResponse{}
		cause := supervisor.ErrRuntimeQuiescenceBusy
		if joined {
			cause = errors.Join(cause, errors.New("private storage fault"))
		}
		result := finishRuntimeRestart(response, from, infrastructure.RuntimeRestartReport{}, cause)
		if joined {
			if result.code != 1 || result.err == nil || result.response.SupervisorControl.NextAction != "stop_and_report" {
				t.Fatalf("mixed failure became safe retry: %+v", result)
			}
		} else if result.code != 3 || result.response.SupervisorControl.State != "blocked" || result.response.SupervisorControl.NextAction != "retry_later" {
			t.Fatalf("pure quiescence refusal lost bounded classification: %+v", result)
		}
	}
}
