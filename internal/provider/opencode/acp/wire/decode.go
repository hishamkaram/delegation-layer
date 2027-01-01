package wire

import (
	"fmt"

	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/outputcheck"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// MaxSessionIDBytes bounds a native session identifier.
const MaxSessionIDBytes = 128

// SessionID decodes a native session identifier in OpenCode's ses_ form.
func SessionID(fields map[string]providerjson.Value, name string) (string, error) {
	id, err := acpwire.RequiredString(fields, name, MaxSessionIDBytes)
	if err != nil || !outputcheck.ValidSessionID(id) {
		return "", fmt.Errorf("%w: invalid %s", acpwire.ErrProtocol, name)
	}
	return id, nil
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
		return false, fmt.Errorf("%w: update _meta: %w", acpwire.ErrProtocol, err)
	}
	if _, child := fields["opencode/child-session"]; !child {
		return false, nil
	}
	child, err := acpwire.RequiredObject(fields, "opencode/child-session", "id")
	if err != nil {
		return false, err
	}
	if id, idErr := acpwire.RequiredString(child, "id", MaxSessionIDBytes); idErr != nil || id == "" {
		return false, fmt.Errorf("%w: child-session update has no child id", acpwire.ErrProtocol)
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
	kind, err := acpwire.RequiredString(fields, "kind", acpwire.MaxControlBytes)
	if err != nil {
		return ""
	}
	return kind
}

// RequireTaskSession reports an update or request for a session other than
// the one this task opened.
func RequireTaskSession(session, observed string) error {
	if session == "" || observed != session {
		return fmt.Errorf("%w: OpenCode ACP frame names another session", taskfault.ErrIdentityMismatch)
	}
	return nil
}
