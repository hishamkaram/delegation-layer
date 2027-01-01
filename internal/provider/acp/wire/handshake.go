package wire

import (
	"fmt"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// Negotiated returns the selected fields of an initialize result, once the agent
// has agreed to ProtocolVersion.
func Negotiated(result providerjson.Value) (map[string]providerjson.Value, error) {
	fields, err := result.Object("protocolVersion", "agentCapabilities", "_meta")
	if err != nil {
		return nil, fmt.Errorf("%w: initialize result: %w", ErrProtocol, err)
	}
	version, ok := fields["protocolVersion"]
	if !ok {
		return nil, fmt.Errorf("%w: initialize result has no protocolVersion", ErrProtocol)
	}
	if raw, rawErr := version.Raw(16); rawErr != nil || string(raw) != strconv.Itoa(ProtocolVersion) {
		return nil, fmt.Errorf("%w: native agent did not negotiate ACP protocol version %d", ErrProtocol, ProtocolVersion)
	}
	return fields, nil
}

// Resumable requires a negotiated agent to offer session/resume, which attaches
// a recorded session without replaying its history as updates.
func Resumable(negotiated map[string]providerjson.Value) error {
	capabilities, err := RequiredObject(negotiated, "agentCapabilities", "sessionCapabilities")
	if err == nil {
		capabilities, err = RequiredObject(capabilities, "sessionCapabilities", "resume")
	}
	if err == nil {
		_, err = RequiredObject(capabilities, "resume")
	}
	if err != nil {
		return fmt.Errorf("native agent does not advertise session/resume: %w", err)
	}
	return nil
}
