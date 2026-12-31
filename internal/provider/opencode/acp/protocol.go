package acp

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/acp/wire"
	ocwire "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/nativemode"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// acpProtocol is the live machine protocol for one finite ACP task. The
// execution core owns stdin, stdout capture, persistence, deadlines and the
// process, and serializes every call. The protocol only translates frames
// through the shared reducer; it has no user channel and emits no user
// interaction events. acpUserProtocol adds both for an interactive task.
type acpProtocol struct {
	session *acpSession
	started bool
}

var _ exectransport.CurrentRecordInteractionProtocol = (*acpProtocol)(nil)

// NewProtocol derives the protocol from the immutable request and the
// core-owned session expectation and identity callback. A continuation must
// expect exactly the request's recorded prior session.
func NewProtocol(request taskspec.TaskRecord, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (*acpProtocol, error) {
	return newProtocol(request, expected, record, nil)
}

// NewInteraction derives the protocol of an interactive task the same way. Its
// one turn takes the task's own ID, because ACP does not name a turn.
func NewInteraction(request taskspec.TaskRecord, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
	protocol, err := newProtocol(request, expected, record, &acpUserChannel{turnID: request.TaskID})
	if err != nil {
		return nil, err
	}
	return &acpUserProtocol{acpProtocol: protocol}, nil
}

func newProtocol(request taskspec.TaskRecord, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error, user *acpUserChannel) (*acpProtocol, error) {
	if record == nil {
		return nil, errors.New("nil OpenCode identity recorder")
	}
	if !filepath.IsAbs(request.CanonicalCwd) {
		return nil, fmt.Errorf("%w: workspace must be absolute", nativemode.ErrUnsupportedProfile)
	}
	prior := request.PriorSession
	if expected.Required != (prior != nil) || (prior != nil && (prior.Provider != opconfig.ProviderOpenCodeRun || prior.ConversationID != expected.ID)) {
		return nil, taskfault.ErrIdentityMismatch
	}
	session, err := newACPSession(request.Mode, request.RequestedConfig, expected, &acpOutbound{cwd: request.CanonicalCwd, record: record})
	if err != nil {
		return nil, err
	}
	session.user = user
	return &acpProtocol{session: session}, nil
}

// acpUserProtocol adds the user channel to the machine protocol.
type acpUserProtocol struct{ *acpProtocol }

var (
	_ exectransport.CurrentRecordInteractionProtocol = (*acpUserProtocol)(nil)
	_ exectransport.WrittenObserver                  = (*acpUserProtocol)(nil)
)

// Encode translates one durable user message into its native frame.
func (p *acpUserProtocol) Encode(message taskinteraction.InteractionMessage) ([]byte, error) {
	return p.session.encode(message)
}

// Written ends the question that a written reply answered. OpenCode confirms no
// answer, so nothing later could end it.
func (p *acpUserProtocol) Written(messageID string) []taskinteraction.InteractionEvent {
	return p.session.user.requests.Written(messageID)
}

// UseRecordCapture opts into callback-scoped record capture, so large native
// frames are parsed in place without a line-length limit.
func (p *acpProtocol) UseRecordCapture() bool { return true }

// Start validates and encodes the whole prompt before any native request, so
// an unencodable brief fails before a session exists. It returns initialize.
func (p *acpProtocol) Start(brief []byte) ([][]byte, error) {
	if p.started {
		return nil, fmt.Errorf("%w: protocol already started", acpwire.ErrProtocol)
	}
	p.started = true
	prompt, err := ocwire.EncodePrompt(brief)
	if err != nil {
		return nil, err
	}
	p.session.outbound.prompt = prompt
	return p.session.begin()
}

// Receive is the line-framed path; live capture uses ReceiveRecord.
func (p *acpProtocol) Receive(line []byte) (exectransport.InteractionUpdate, error) {
	return p.ReceiveRecord(providerjson.Value{Reader: bytes.NewReader(line), End: int64(len(line))})
}

// ReceiveRecord consumes one callback-scoped stdout record. Records after the
// terminal response are still validated, and none of them may send a frame.
func (p *acpProtocol) ReceiveRecord(value providerjson.Value) (exectransport.InteractionUpdate, error) {
	if !p.started {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: native output before the protocol started", acpwire.ErrProtocol)
	}
	return p.session.receive(value)
}

// Complete reports the protocol verdict: only an end_turn response to the
// task's own prompt completes. EOF, text or process exit alone never do.
func (p *acpProtocol) Complete() error { return p.session.completion() }
