package runtimesession

import (
	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

// Runtime session statuses and codes on the public wire contract. The field is
// macOS-only and advisory: it never changes a command's exit code, failure or
// next action by itself.
const (
	GUI     = "gui"
	NonGUI  = "non_gui"
	Unknown = "unknown"
	Absent  = "absent"

	NotGUI = "runtime_session_not_gui"

	// RestartInGUI is collect's next action for a Claude
	// authentication failure recorded in a non-GUI session.
	RestartInGUI = "restart_runtime_in_gui_session"

	runtimeSessionStartedOutsideGUI = "runtime_started_outside_gui_session"
	runtimeSessionNotGUIMessage     = "The runtime was started outside this user's GUI login session; Keychain-backed providers such as claude:print may fail to authenticate. See docs/cli-reference.md#macos-login-session."
)

// Response reports the macOS security session in which the
// private runtime that runs provider tasks was started.
type Response struct {
	Status   string    `json:"status"`
	Warnings []Warning `json:"warnings,omitempty"`
}

// Warning is one bounded, sanitized advisory. It carries no
// session IDs, process IDs, paths or raw errors.
type Warning struct {
	Code       string `json:"code"`
	ReasonCode string `json:"reason_code"`
	Message    string `json:"message"`
}

// Project maps the passive daemon observation to the public
// advisory. Any unverified observation is unknown, never GUI.
func Project(observed pueue.RuntimeSession, observeErr error) *Response {
	if observeErr != nil {
		return &Response{Status: Unknown}
	}
	switch observed.State {
	case pueue.RuntimeSessionAbsent:
		return &Response{Status: Absent}
	case pueue.RuntimeSessionRecorded:
		return projectRecordedRuntimeSession(observed.Session)
	case pueue.RuntimeSessionUnknown, pueue.RuntimeSessionUnrecorded:
		return &Response{Status: Unknown}
	}
	return &Response{Status: Unknown}
}

func projectRecordedRuntimeSession(session macsession.Observation) *Response {
	switch session.Status() {
	case macsession.StatusGUI:
		return &Response{Status: GUI}
	case macsession.StatusNonGUI:
		return &Response{Status: NonGUI, Warnings: []Warning{{
			Code: NotGUI, ReasonCode: runtimeSessionStartedOutsideGUI, Message: runtimeSessionNotGUIMessage,
		}}}
	case macsession.StatusUnknown:
		return &Response{Status: Unknown}
	}
	return &Response{Status: Unknown}
}
