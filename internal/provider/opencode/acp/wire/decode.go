package wire

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/outputcheck"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

const (
	MaxControlBytes   = 4096
	maxACPRequestID   = 64
	maxACPStopReason  = 64
	MaxSessionIDBytes = 128
)

// ErrProtocol reports an ACP frame the adapter cannot accept. It is a
// protocol fault, never a native completion.
var ErrProtocol = errors.New("OpenCode ACP protocol violation")

type acpMessageKind int

const (
	Response acpMessageKind = iota + 1
	Request
	Notification
)

// Message holds the selected members of one inbound JSON-RPC 2.0 frame.
// The values are callback-scoped ranges; no frame bytes are retained.
type Message struct {
	Kind   acpMessageKind
	Method string
	ID     providerjson.Value
	Params providerjson.Value
	Result providerjson.Value
	Err    providerjson.Value
	Failed bool
}

// Decode classifies one frame. Duplicate critical members are
// refused by the record view; unknown members are validated and skipped.
func Decode(value providerjson.Value) (Message, error) {
	fields, err := value.Object("jsonrpc", "id", "method", "params", "result", "error")
	if err != nil {
		return Message{}, fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	version, err := RequiredString(fields, "jsonrpc", MaxControlBytes)
	if err != nil || version != "2.0" {
		return Message{}, fmt.Errorf("%w: JSON-RPC version is not 2.0", ErrProtocol)
	}
	id, hasID := fields["id"]
	result, hasResult := fields["result"]
	failure, hasError := fields["error"]
	message := Message{ID: id, Params: fields["params"], Result: result, Err: failure, Failed: hasError}
	if _, hasMethod := fields["method"]; hasMethod {
		if message.Method, err = RequiredString(fields, "method", MaxControlBytes); err != nil || message.Method == "" {
			return Message{}, fmt.Errorf("%w: method is not a nonempty string", ErrProtocol)
		}
		if hasResult || hasError {
			return Message{}, fmt.Errorf("%w: request carries a result or error", ErrProtocol)
		}
		message.Kind = Notification
		if hasID {
			message.Kind = Request
		}
		return message, nil
	}
	if !hasID || hasResult == hasError {
		return Message{}, fmt.Errorf("%w: frame is neither a request, notification nor response", ErrProtocol)
	}
	message.Kind = Response
	return message, nil
}

// ResponseID returns the integer identifier of a response. The adapter
// sends only integer IDs, so any other token cannot answer its requests.
func ResponseID(value providerjson.Value) (int64, error) {
	raw, err := value.Raw(maxACPRequestID)
	if err != nil {
		return 0, fmt.Errorf("%w: response id: %w", ErrProtocol, err)
	}
	id, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil || strconv.FormatInt(id, 10) != string(raw) {
		return 0, fmt.Errorf("%w: response id is not an adapter request id", ErrProtocol)
	}
	return id, nil
}

// RequestID returns the raw JSON token of a native request identifier so a
// reply can echo it exactly. Only strings and integers are accepted.
func RequestID(value providerjson.Value) (json.RawMessage, error) {
	raw, err := value.Raw(maxACPRequestID)
	if err != nil {
		return nil, fmt.Errorf("%w: native request id: %w", ErrProtocol, err)
	}
	if len(raw) > 0 && raw[0] == '"' {
		return raw, nil
	}
	if _, parseErr := strconv.ParseInt(string(raw), 10, 64); parseErr != nil {
		return nil, fmt.Errorf("%w: native request id must be a string or integer", ErrProtocol)
	}
	return raw, nil
}

func RequiredString(fields map[string]providerjson.Value, name string, limit int) (string, error) {
	value, ok := fields[name]
	if !ok {
		return "", fmt.Errorf("%w: missing %s", ErrProtocol, name)
	}
	text, err := value.String(limit)
	if err != nil {
		return "", fmt.Errorf("%w: %s: %w", ErrProtocol, name, err)
	}
	return text, nil
}

func RequiredObject(fields map[string]providerjson.Value, name string, names ...string) (map[string]providerjson.Value, error) {
	value, ok := fields[name]
	if !ok {
		return nil, fmt.Errorf("%w: missing %s", ErrProtocol, name)
	}
	selected, err := value.Object(names...)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrProtocol, name, err)
	}
	return selected, nil
}

// SessionID decodes a native session identifier in OpenCode's ses_ form.
func SessionID(fields map[string]providerjson.Value, name string) (string, error) {
	id, err := RequiredString(fields, name, MaxSessionIDBytes)
	if err != nil || !outputcheck.ValidSessionID(id) {
		return "", fmt.Errorf("%w: invalid %s", ErrProtocol, name)
	}
	return id, nil
}

// ErrorCode returns the integer code of a JSON-RPC error object. The native
// message is never copied; it stays in sealed raw stdout.
func ErrorCode(value providerjson.Value) (int64, error) {
	fields, err := value.Object("code")
	if err != nil {
		return 0, fmt.Errorf("%w: JSON-RPC error: %w", ErrProtocol, err)
	}
	code, ok := fields["code"]
	if !ok {
		return 0, fmt.Errorf("%w: JSON-RPC error has no code", ErrProtocol)
	}
	raw, err := code.Raw(32)
	if err != nil {
		return 0, fmt.Errorf("%w: JSON-RPC error code: %w", ErrProtocol, err)
	}
	parsed, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: JSON-RPC error code is not an integer", ErrProtocol)
	}
	return parsed, nil
}

// StopReason decodes a bounded native stop-reason token. It is recorded in
// a refusal, so only lowercase ASCII letters and underscores are accepted.
func StopReason(fields map[string]providerjson.Value) (string, error) {
	reason, err := RequiredString(fields, "stopReason", maxACPStopReason)
	if err != nil {
		return "", err
	}
	if reason == "" || strings.ContainsFunc(reason, func(r rune) bool { return (r < 'a' || r > 'z') && r != '_' }) {
		return "", fmt.Errorf("%w: stopReason is not a native token", ErrProtocol)
	}
	return reason, nil
}

// ChildTagged reports whether a session update belongs to a child session.
// Without the child-session capability, OpenCode marks every child update
// with update._meta["opencode/child-session"], an object naming the child.
func ChildTagged(update map[string]providerjson.Value) (bool, error) {
	meta, ok := update["_meta"]
	if !ok {
		return false, nil
	}
	fields, err := meta.Object("opencode/child-session")
	if err != nil {
		return false, fmt.Errorf("%w: update _meta: %w", ErrProtocol, err)
	}
	if _, child := fields["opencode/child-session"]; !child {
		return false, nil
	}
	child, err := RequiredObject(fields, "opencode/child-session", "id")
	if err != nil {
		return false, err
	}
	if id, idErr := RequiredString(child, "id", MaxSessionIDBytes); idErr != nil || id == "" {
		return false, fmt.Errorf("%w: child-session update has no child id", ErrProtocol)
	}
	return true, nil
}

// ToolKind reads the optional kind of a permission request's tool call. The
// kind only explains a refusal, so an absent or unusable one is "", never a
// protocol fault.
func ToolKind(toolCall providerjson.Value) string {
	fields, err := toolCall.Object("kind")
	if err != nil {
		return ""
	}
	kind, err := RequiredString(fields, "kind", MaxControlBytes)
	if err != nil {
		return ""
	}
	return kind
}

// PermissionOption returns the optionId of the first offered option of the
// wanted kind, or "" when none is offered. Every option must have a nonempty
// optionId and a kind.
func PermissionOption(options providerjson.Value, kind string) (string, error) {
	selected := ""
	err := options.Array(func(option providerjson.Value) error {
		fields, err := option.Object("optionId", "kind")
		if err != nil {
			return fmt.Errorf("%w: permission option: %w", ErrProtocol, err)
		}
		id, err := RequiredString(fields, "optionId", MaxControlBytes)
		if err != nil || id == "" {
			return fmt.Errorf("%w: permission option has no optionId", ErrProtocol)
		}
		offered, err := RequiredString(fields, "kind", MaxControlBytes)
		if err != nil {
			return err
		}
		if selected == "" && offered == kind {
			selected = id
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("%w: permission options: %w", ErrProtocol, err)
	}
	return selected, nil
}

// RequireTaskSession reports an update or request for a session other than
// the one this task opened.
func RequireTaskSession(session, observed string) error {
	if session == "" || observed != session {
		return fmt.Errorf("%w: OpenCode ACP frame names another session", taskfault.ErrIdentityMismatch)
	}
	return nil
}
