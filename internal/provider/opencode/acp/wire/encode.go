// Package wire holds the ACP messages that only OpenCode uses: its session ID
// form, prompt headers, steering extension and child-session tags.
package wire

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

const (
	// BriefHeader is a visible text block sent before the exact brief.
	// OpenCode joins visible prompt text and runs a native command when the
	// trimmed result starts with "/name"; this header never does, so a brief
	// such as "/compact" is delivered as literal task text. The brief itself
	// is never modified or restricted.
	BriefHeader = "Delegated task brief. The next text block is the exact task supplied by the requester."

	// ConfigEffort is OpenCode's option for the effort of the current model.
	ConfigEffort = "effort"

	// WorstRequestID exceeds every request ID the adapter sends. With the
	// longest accepted session ID it bounds the prompt frame before any
	// native request is sent.
	WorstRequestID = int64(1) << 62
)

// ErrBrief reports a brief that cannot be carried as ACP text.
var ErrBrief = errors.New("OpenCode ACP text content requires a nonempty UTF-8 brief within the brief size limit")

// EncodePrompt validates the brief and returns the exact ACP prompt array:
// the fixed header text block followed by the unmodified brief. It proves that
// the prompt frame fits the native limit with the longest accepted session
// identifier and request ID, so an unencodable brief fails before initialize.
func EncodePrompt(brief []byte) (json.RawMessage, error) {
	if len(brief) == 0 || len(brief) > task.MaxBriefSize || !utf8.Valid(brief) {
		return nil, ErrBrief
	}
	content, err := acpwire.TextPrompt(BriefHeader, string(brief))
	if err != nil {
		return nil, err
	}
	worst := acpwire.PromptParams{SessionID: strings.Repeat("s", MaxSessionIDBytes), Prompt: content}
	if _, err = acpwire.EncodeRequest(WorstRequestID, acpwire.MethodSessionPrompt, worst); err != nil {
		return nil, err
	}
	return content, nil
}

// EncodeMethodNotFound refuses a request this client does not support.
func EncodeMethodNotFound(id json.RawMessage) ([]byte, error) {
	return acpwire.EncodeError(id, acpwire.CodeMethodNotFound, "method not supported by the Delegate OpenCode ACP client")
}
