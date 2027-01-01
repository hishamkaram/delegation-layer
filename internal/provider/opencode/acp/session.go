package acp

import (
	"encoding/json"
	"errors"
	"fmt"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/accounting"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/stdoutline"
	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/question"
	ocwire "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/nativemode"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/outputcheck"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

var (
	// errACPIncomplete marks a stream that ended without the terminal response
	// to the task's single session/prompt request.
	errACPIncomplete = errors.New("OpenCode ACP turn did not complete")
	// errACPTurnFailed marks a terminal native result other than end_turn: a
	// JSON-RPC error, an unacknowledged configuration, or another stop reason.
	errACPTurnFailed = errors.New("OpenCode ACP turn did not end successfully")
)

// acpPhase names the single outstanding adapter request. The adapter sends
// one request at a time, so every response matches exactly one ID.
type acpPhase int

const (
	acpPhaseNew acpPhase = iota
	acpPhaseInitializing
	acpPhaseOpening
	acpPhaseConfiguring
	acpPhasePrompting
	acpPhaseTerminal
)

// acpTerminal classifies how the native turn ended.
type acpTerminal int

const (
	acpTerminalNone acpTerminal = iota
	acpTerminalEndTurn
	acpTerminalStopped
	acpTerminalNativeError
	acpTerminalUnacknowledged
)

// acpSetting is one native session configuration option, applied in order.
type acpSetting struct {
	id    string
	value string
}

// acpOutbound encodes the live session's requests. A replay has none: the
// sealed stream carries only native output, and the deterministic request
// sequence is reconstructed from the immutable request.
type acpOutbound struct {
	cwd    string
	prompt json.RawMessage
	record func(tasksession.SessionIdentity) error
}

// acpSession is the single reducer over one ACP stdout stream. The live
// protocol and the sealed-evidence interpreter feed it the same records in
// the same order, so both reach the same state. It retains only bounded
// identifiers, its phase, the terminal classification, optional usage, the
// refused actions, the first unshown question, the user channel of an
// interactive task and the answer accumulator; it never retains frame bytes or
// answer text.
type acpSession struct {
	mode     string
	expected string
	settings []acpSetting
	outbound *acpOutbound
	session  string
	method   string
	pending  int64
	nextID   int64
	applied  int
	phase    acpPhase
	terminal acpTerminal
	// stopReason is the validated native token of a non-end_turn response.
	stopReason string
	detail     string
	fault      error
	answer     acpAnswer
	usage      accounting.Usage
	// record is the stdout record being consumed.
	record  stdoutline.Location
	refused acpRefusedPermissions
	// questions observes unshown questions for acp-v2. The live protocol and
	// acp-v1 attach none.
	questions *question.Observer
	// user is the user channel. An ordinary task has none.
	user *acpUserChannel
}

// acpSettings returns the native options set before the prompt: the agent for
// the permission mode, then an explicitly requested model and effort,
// unchanged. Model precedes effort because OpenCode's effort option belongs
// to the current model. An omitted or "default" effort sends nothing.
func acpSettings(mode string, requested taskrequest.TaskConfig) ([]acpSetting, error) {
	agent, err := nativemode.Agent(mode)
	if err != nil {
		return nil, err
	}
	settings := []acpSetting{{id: acpwire.ConfigMode, value: agent}}
	if requested.Model != "" {
		settings = append(settings, acpSetting{id: acpwire.ConfigModel, value: requested.Model})
	}
	if nativemode.ExplicitEffort(requested.Effort) {
		settings = append(settings, acpSetting{id: ocwire.ConfigEffort, value: requested.Effort})
	}
	return settings, nil
}

// newACPSession validates the session expectation for mode and settings.
func newACPSession(mode string, requested taskrequest.TaskConfig, expected tasksession.SessionExpectation, outbound *acpOutbound) (*acpSession, error) {
	if (expected.Required && !outputcheck.ValidSessionID(expected.ID)) || (!expected.Required && expected.ID != "") {
		return nil, taskfault.ErrIdentityMismatch
	}
	settings, err := acpSettings(mode, requested)
	if err != nil {
		return nil, err
	}
	return &acpSession{mode: mode, expected: expected.ID, settings: settings, outbound: outbound, nextID: 1}, nil
}

// begin sends initialize as request 1. A live session has validated and
// encoded its prompt before this point.
func (s *acpSession) begin() ([][]byte, error) {
	if s.phase != acpPhaseNew {
		return nil, fmt.Errorf("%w: protocol already started", acpwire.ErrProtocol)
	}
	update, err := acpSend(s, acpPhaseInitializing, acpwire.MethodInitialize, acpwire.NewInitializeParams(s.user != nil))
	return update.Outbound, err
}

// receive consumes one stdout record. A fault is sticky: no later record can
// complete the turn, and the live engine stops consuming at the first one.
func (s *acpSession) receive(value providerjson.Value) (exectransport.InteractionUpdate, error) {
	if s.fault != nil {
		return exectransport.InteractionUpdate{}, s.fault
	}
	s.record = stdoutline.Location{Line: s.record.Line + 1, Offset: value.Start}
	update, err := s.dispatch(value)
	if err != nil {
		s.fault = err
	}
	return update, err
}

func (s *acpSession) dispatch(value providerjson.Value) (exectransport.InteractionUpdate, error) {
	message, err := acpwire.Decode(value)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	switch message.Kind {
	case acpwire.Request:
		return s.agentRequest(message)
	case acpwire.Notification:
		return s.notification(message)
	case acpwire.Response:
		return s.response(message)
	default:
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: unknown frame kind", acpwire.ErrProtocol)
	}
}

// completion is the protocol verdict. It is stable after the stream ends.
func (s *acpSession) completion() error {
	if s.fault != nil {
		return s.fault
	}
	switch s.terminal {
	case acpTerminalNone:
		return fmt.Errorf("%w: no response to the task prompt was observed", errACPIncomplete)
	case acpTerminalEndTurn:
		return nil
	case acpTerminalStopped, acpTerminalNativeError, acpTerminalUnacknowledged:
		return fmt.Errorf("%w: %s", errACPTurnFailed, s.detail)
	default:
		return fmt.Errorf("%w: unknown terminal state", acpwire.ErrProtocol)
	}
}

// acpSend encodes the next deterministic request and makes it the only
// outstanding one. Request IDs are 1, 2, 3... in send order. A replay
// advances identically but encodes nothing.
func acpSend[P any](s *acpSession, next acpPhase, method string, params P) (exectransport.InteractionUpdate, error) {
	id := s.nextID
	s.pending, s.method, s.nextID, s.phase = id, method, id+1, next
	if s.outbound == nil {
		return exectransport.InteractionUpdate{}, nil
	}
	frame, err := acpwire.EncodeRequest(id, method, params)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	return exectransport.InteractionUpdate{Outbound: [][]byte{frame}}, nil
}

// reply returns one encoded reply to a native request; a replay sends none.
func (s *acpSession) reply(encode func() ([]byte, error)) (exectransport.InteractionUpdate, error) {
	if s.outbound == nil {
		return exectransport.InteractionUpdate{}, nil
	}
	frame, err := encode()
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	return exectransport.InteractionUpdate{Outbound: [][]byte{frame}}, nil
}

// finish records the terminal classification and ends native input. No
// request is outstanding afterward, so any later response is a duplicate.
func (s *acpSession) finish(terminal acpTerminal, detail string) exectransport.InteractionUpdate {
	s.phase, s.terminal, s.detail, s.pending, s.method = acpPhaseTerminal, terminal, detail, 0, ""
	if s.outbound != nil {
		s.outbound.prompt = nil
	}
	return exectransport.InteractionUpdate{Done: true}
}
