package acp

import "errors"

var (
	errAuthentication = errors.New("the Antigravity CLI is not signed in")
	errIncomplete     = errors.New("the Antigravity CLI ended before it answered every prompt")
)

// turnError is a failure that Antigravity reported. code is a bounded refusal
// suffix; neither part copies provider text.
type turnError struct{ code, detail string }

func (f *turnError) Error() string { return f.detail }

var (
	errStartRefused  = &turnError{"start_refused", "Antigravity refused to start an ACP connection"}
	errOpenRefused   = &turnError{"conversation_refused", "Antigravity did not open the conversation"}
	errPromptRefused = &turnError{"native_error", "Antigravity answered the running turn with an error"}
	errNotice        = &turnError{"failure_notice", "Antigravity ended its turn with a failure notice instead of an answer"}
)

func errStopped(reason string) error {
	return &turnError{"stop_reason=" + reason, "Antigravity stopped before it finished its turn"}
}
