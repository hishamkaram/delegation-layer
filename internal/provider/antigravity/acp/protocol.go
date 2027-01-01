// Package acp runs an interactive Antigravity task through agy acp, which takes
// guidance and asks questions while it works. One protocol serves the live run
// and the replay of its sealed output, so both reach the same end.
package acp

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"unicode/utf8"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/accounting"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation/declined"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation/pending"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation/typed"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/stdoutline"
	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/acp/answer"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/acp/prompt"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/acp/setting"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	printidentity "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/identity"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

type phase uint8

const (
	// unstarted sent nothing yet.
	unstarted phase = iota
	// initializing awaits the protocol version.
	initializing
	// opening awaits the conversation.
	opening
	// configuring awaits the session options, one at a time.
	configuring
	// prompting lasts from the brief until every prompt is answered.
	prompting
	// finished ignores what Antigravity still prints, except another answer.
	finished
)

type protocol struct {
	taskID   string
	mode     string
	cwd      string
	expected tasksession.SessionExpectation
	record   func(tasksession.SessionIdentity) error
	brief    string

	phase   phase
	request int64 // ID of the setup request that awaits its answer
	session string
	options *setting.Plan
	prompts prompt.Log
	text    *answer.Text
	usage   accounting.Usage
	// refusedLast is true when the latest answer to a prompt was an error.
	refusedLast bool
	questions   pending.Requests[typed.Form]
	declined    declined.Log

	// at is the record being read, and answeredAt the latest one that answered a
	// prompt successfully.
	at         stdoutline.Location
	answeredAt stdoutline.Location
	replay     bool
}

// NewProtocol returns the live protocol of one task. record saves the
// conversation before the brief is sent.
func NewProtocol(request taskspec.TaskRecord, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
	if record == nil {
		return nil, errors.New("nil Antigravity identity recorder")
	}
	if !filepath.IsAbs(request.CanonicalCwd) {
		return nil, fmt.Errorf("%w: workspace must be absolute", agycontract.ErrUnsupportedProfile)
	}
	prior := request.PriorSession
	if expected.Required != (prior != nil) || (prior != nil && (prior.Provider != agycontract.Provider || prior.ConversationID != expected.ID)) {
		return nil, taskfault.ErrIdentityMismatch
	}
	p, err := newReducer(request.RequestedConfig, expected)
	if err != nil {
		return nil, err
	}
	p.taskID, p.cwd, p.record = request.TaskID, request.CanonicalCwd, record
	return p, nil
}

func newReducer(config taskrequest.TaskConfig, expected tasksession.SessionExpectation) (*protocol, error) {
	if expected.Required != (expected.ID != "") || (expected.Required && !printidentity.ValidConversationID(expected.ID)) {
		return nil, taskfault.ErrIdentityMismatch
	}
	return &protocol{mode: config.Permission, expected: expected, options: setting.NewPlan(config), text: &answer.Text{}}, nil
}

func (p *protocol) UseRecordCapture() bool { return true }

func (p *protocol) Start(brief []byte) ([][]byte, error) {
	if p.phase != unstarted || len(brief) == 0 || !utf8.Valid(brief) {
		return nil, taskinteraction.ErrInteractionRequest
	}
	p.brief = string(brief)
	update, err := send(p, initializing, acpwire.MethodInitialize, acpwire.NewInitializeParams(true))
	return update.Outbound, err
}

func (p *protocol) Receive(line []byte) (exectransport.InteractionUpdate, error) {
	return p.ReceiveRecord(providerjson.Value{Reader: bytes.NewReader(line), End: int64(len(line))})
}

func (p *protocol) ReceiveRecord(value providerjson.Value) (exectransport.InteractionUpdate, error) {
	if p.phase == finished {
		return exectransport.InteractionUpdate{}, afterEnd(value)
	}
	p.at = stdoutline.Location{Line: p.at.Line + 1, Offset: value.Start}
	message, err := acpwire.Decode(value)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	switch message.Kind {
	case acpwire.Response:
		return p.response(message)
	case acpwire.Request:
		return p.nativeRequest(message)
	case acpwire.Notification:
		return exectransport.InteractionUpdate{}, p.notification(message)
	default:
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: unknown message kind", acpwire.ErrProtocol)
	}
}

// afterEnd refuses an answer that arrives when nothing waits for one. The sealed
// output does not show which prompts were sent, so a replay could take it for
// the end of the turn. Nothing else that comes then belongs to the turn.
func afterEnd(value providerjson.Value) error {
	message, err := acpwire.Decode(value)
	if err == nil && message.Kind == acpwire.Response {
		return fmt.Errorf("%w: answer after the turn ended", acpwire.ErrProtocol)
	}
	return nil
}

func (p *protocol) response(message acpwire.Message) (exectransport.InteractionUpdate, error) {
	id, own, err := prompt.ID(message.ID)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if own {
		return p.promptAnswer(id, message)
	}
	request, err := acpwire.ResponseID(message.ID)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if request != p.request {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: answer to a request that was not sent", acpwire.ErrProtocol)
	}
	return p.setupAnswer(message)
}

// ObserveClosing looks only for a request that Antigravity sends after its input
// was closed. No answer can reach it, so waiting for one can keep it running.
func (p *protocol) ObserveClosing(value providerjson.Value) exectransport.Progress {
	message, err := acpwire.Decode(value)
	if err != nil || message.Kind != acpwire.Request {
		return exectransport.ProgressUnchanged
	}
	return exectransport.ProgressBlocked
}

// Written ends the question that a written reply answered. Antigravity confirms
// no answer, so nothing later could end it.
func (p *protocol) Written(messageID string) []taskinteraction.InteractionEvent {
	return p.questions.Written(messageID)
}

// Complete reports whether every prompt was answered. Text, an answer to an
// earlier prompt or the end of the process alone never complete a turn.
func (p *protocol) Complete() error {
	switch {
	case p.refusedLast:
		return errPromptRefused
	case !p.prompts.BriefAnswered() || p.prompts.Waiting():
		return errIncomplete
	default:
		return nil
	}
}

var (
	_ exectransport.CurrentRecordInteractionProtocol = (*protocol)(nil)
	_ exectransport.InteractionProtocol              = (*protocol)(nil)
	_ exectransport.WrittenObserver                  = (*protocol)(nil)
	_ exectransport.ClosingObserver                  = (*protocol)(nil)
)
