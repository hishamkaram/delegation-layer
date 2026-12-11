package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorcore "github.com/hishamkaram/delegation-layer/internal/supervisor"
)

// Runtime session statuses and codes on the public wire contract. The field is
// macOS-only and advisory: it never changes a command's exit code, failure or
// next action by itself.
const (
	RuntimeSessionGUI     = "gui"
	RuntimeSessionNonGUI  = "non_gui"
	RuntimeSessionUnknown = "unknown"
	RuntimeSessionAbsent  = "absent"

	RuntimeSessionNotGUI = "runtime_session_not_gui"

	// restartRuntimeInGUISession is collect's next action for a Claude
	// authentication failure recorded in a non-GUI session.
	restartRuntimeInGUISession = "restart_runtime_in_gui_session"
	restartRuntimeGuidance     = "The provider ran outside this user's GUI login session, where the login Keychain may be unavailable; logging in again may not help. Restart the runtime from the GUI login session: see docs/cli-reference.md#macos-login-session."

	runtimeSessionStartedOutsideGUI = "runtime_started_outside_gui_session"
	runtimeSessionNotGUIMessage     = "The runtime was started outside this user's GUI login session; Keychain-backed providers such as claude:print may fail to authenticate. See docs/cli-reference.md#macos-login-session."
)

// RuntimeSessionResponse reports the macOS security session in which the
// private runtime that runs provider tasks was started.
type RuntimeSessionResponse struct {
	Status   string                  `json:"status"`
	Warnings []RuntimeSessionWarning `json:"warnings,omitempty"`
}

// RuntimeSessionWarning is one bounded, sanitized advisory. It carries no
// session IDs, process IDs, paths or raw errors.
type RuntimeSessionWarning struct {
	Code       string `json:"code"`
	ReasonCode string `json:"reason_code"`
	Message    string `json:"message"`
}

// projectRuntimeSession maps the passive daemon observation to the public
// advisory. Any unverified observation is unknown, never GUI.
func projectRuntimeSession(observed pueue.RuntimeSession, observeErr error) *RuntimeSessionResponse {
	if observeErr != nil {
		return &RuntimeSessionResponse{Status: RuntimeSessionUnknown}
	}
	switch observed.State {
	case pueue.RuntimeSessionAbsent:
		return &RuntimeSessionResponse{Status: RuntimeSessionAbsent}
	case pueue.RuntimeSessionRecorded:
		return projectRecordedRuntimeSession(observed.Session)
	case pueue.RuntimeSessionUnknown, pueue.RuntimeSessionUnrecorded:
		return &RuntimeSessionResponse{Status: RuntimeSessionUnknown}
	}
	return &RuntimeSessionResponse{Status: RuntimeSessionUnknown}
}

func projectRecordedRuntimeSession(session macsession.Observation) *RuntimeSessionResponse {
	switch session.Status() {
	case macsession.StatusGUI:
		return &RuntimeSessionResponse{Status: RuntimeSessionGUI}
	case macsession.StatusNonGUI:
		return &RuntimeSessionResponse{Status: RuntimeSessionNonGUI, Warnings: []RuntimeSessionWarning{{
			Code: RuntimeSessionNotGUI, ReasonCode: runtimeSessionStartedOutsideGUI, Message: runtimeSessionNotGUIMessage,
		}}}
	case macsession.StatusUnknown:
		return &RuntimeSessionResponse{Status: RuntimeSessionUnknown}
	}
	return &RuntimeSessionResponse{Status: RuntimeSessionUnknown}
}

// attachRuntimeSession adds the passive macOS runtime-session observation to a
// supervisor command result. It is omitted where sessions are not observable.
func attachRuntimeSession(parent context.Context, root string, deps Dependencies, result *commandResult) {
	if !macsession.Supported() || parent == nil || root == "" || result == nil {
		return
	}
	options := supervisorControlOptions(deps)
	// The observation runs after the command, so it keeps the command's values
	// but not its cancellation, under its own control deadline.
	ctx, cancel := supervisorcore.ControlContextWithParent(context.WithoutCancel(parent), options)
	defer cancel()
	observed, err := pueue.ObservePrivateRuntimeSession(ctx, root, options)
	result.response.RuntimeSession = projectRuntimeSession(observed, err)
}

// writeHumanRecoveryGuidance prints the session-aware recovery advice, which
// human output otherwise conveys only through the provider's login diagnostic.
func writeHumanRecoveryGuidance(output *strings.Builder, failure *DispatchFailureResponse) {
	if failure == nil || failure.ReasonCode != RuntimeSessionNotGUI {
		return
	}
	fmt.Fprintf(output, "guidance next_action=%s reason_code=%s message=%s\n", failure.NextAction, failure.ReasonCode, restartRuntimeGuidance)
}

func writeHumanRuntimeSession(output *strings.Builder, session *RuntimeSessionResponse) {
	if session == nil {
		return
	}
	fmt.Fprintf(output, "runtime_session=%s\n", session.Status)
	for _, warning := range session.Warnings {
		fmt.Fprintf(output, "runtime_session_warning code=%s reason_code=%s message=%s\n", warning.Code, warning.ReasonCode, warning.Message)
	}
}
