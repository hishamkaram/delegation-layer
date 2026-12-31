// Package interaction runs a Pi task through Pi's RPC mode, which accepts
// guidance while Pi works. One protocol serves the live run and the replay of
// its sealed output, so both reach the same end.
package interaction

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pievent "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/event"
	pistream "github.com/hishamkaram/delegation-layer/internal/provider/pi/stream"
	"github.com/hishamkaram/delegation-layer/internal/provider/pi/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Command IDs, which Pi repeats in its answers.
const (
	identityID  = "delegate-session"
	briefID     = "delegate-brief"
	stateID     = "delegate-state"
	steerPrefix = "delegate-steer-"
)

// Pi's answers to a prompt or a steering message.
const (
	dispositionStarted = "started"
	dispositionQueued  = "queued"
	dispositionHandled = "handled"
)

const fieldLimit = 128

type phase uint8

const (
	// unstarted sent nothing yet.
	unstarted phase = iota
	// identifying awaits the session. Pi reads no input before its extensions
	// have started.
	identifying
	// submitting awaits Pi's answer to the brief.
	submitting
	// starting awaits the first event of the run that the brief started.
	starting
	// running lasts until Pi is idle after it settled.
	running
	// finished ignores whatever Pi still prints.
	finished
)

type protocol struct {
	taskID   string
	mode     string
	expected tasksession.SessionExpectation
	record   func(tasksession.SessionIdentity) error
	brief    string
	phase    phase
	session  string
	turns    *pistream.Turns
	guidance guidance
	// compacting is true while Pi summarizes the session, which can follow
	// settlement and can be followed by another run.
	compacting bool
	// stateChecks counts the idle questions Pi still owes an answer, and
	// staleChecks those among them that Pi can answer before it reads the last
	// reply to an extension.
	stateChecks, staleChecks int
	// declined is true once an extension's question was turned down.
	declined bool
	// blocked is true while Pi has not started and an extension has asked a
	// question without a time limit, which can hold it forever.
	blocked bool
	// askedAtExit is true once an extension asked a question after Delegate had
	// closed Pi's input, so that no answer could reach it.
	askedAtExit bool
	replay      bool
}

// NewProtocol returns the live protocol of one task. record saves the session
// before the brief is sent.
func NewProtocol(request taskspec.TaskRecord, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
	if expected.Required != (expected.ID != "") || (expected.Required && !picontract.ValidSessionID(expected.ID)) {
		return nil, taskfault.ErrIdentityMismatch
	}
	if record == nil {
		return nil, errors.New("nil Pi identity recorder")
	}
	return &protocol{taskID: request.TaskID, mode: request.Mode, expected: expected, record: record, turns: pistream.NewTurns()}, nil
}

// newReplay returns the protocol that reads a sealed run. It compares no
// expected session, because the interpreter judges identity.
func newReplay() *protocol {
	return &protocol{phase: identifying, turns: pistream.NewTurns(), replay: true}
}

func (p *protocol) UseRecordCapture() bool { return true }

func (p *protocol) Start(brief []byte) ([][]byte, error) {
	if p.phase != unstarted || len(brief) == 0 || !utf8.Valid(brief) {
		return nil, taskinteraction.ErrInteractionRequest
	}
	p.brief = string(brief)
	p.phase = identifying
	frame, err := command(identityID, "get_state", "")
	return [][]byte{frame}, err
}

func command(id, kind, message string) ([]byte, error) {
	return json.Marshal(struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Message string `json:"message,omitempty"`
	}{id, kind, message})
}

func (p *protocol) Receive(line []byte) (exectransport.InteractionUpdate, error) {
	return p.ReceiveRecord(providerjson.Value{Reader: bytes.NewReader(line), End: int64(len(line))})
}

func (p *protocol) ReceiveRecord(value providerjson.Value) (exectransport.InteractionUpdate, error) {
	if p.phase == finished {
		return exectransport.InteractionUpdate{}, nil
	}
	event, err := pievent.DecodeRecord(value, true)
	if err != nil {
		return exectransport.InteractionUpdate{}, invalidOutput(err)
	}
	switch event.Type {
	case pievent.Response:
		return p.response(value)
	case pievent.ExtensionRequest:
		return p.extensionRequest(value)
	case pievent.QueueUpdate:
		return p.steeringList(value)
	default:
		return p.runEvent(event)
	}
}

// ObserveClosing looks only for a question that an extension asks while Pi
// closes, because it can keep Pi from closing. Nothing else that Pi prints then,
// valid or not, changes the run.
func (p *protocol) ObserveClosing(value providerjson.Value) exectransport.Progress {
	event, err := pievent.DecodeRecord(value, true)
	if err != nil || event.Type != pievent.ExtensionRequest {
		return exectransport.ProgressUnchanged
	}
	dialog, awaited, err := pievent.DecodeDialog(value)
	if err != nil || !awaited {
		return exectransport.ProgressUnchanged
	}
	p.askedAtExit = true
	if dialog.Timed {
		return exectransport.ProgressUnchanged
	}
	return exectransport.ProgressBlocked
}

// runEvent applies one event of the run that the brief started. Pi starts that
// run only after it answered the brief, so earlier events belong to startup.
func (p *protocol) runEvent(event pievent.Record) (exectransport.InteractionUpdate, error) {
	if p.phase < starting {
		return exectransport.InteractionUpdate{}, nil
	}
	if err := p.turns.Observe(event); err != nil {
		return exectransport.InteractionUpdate{}, invalidOutput(err)
	}
	switch event.Type {
	case pievent.AgentStart:
		return p.ready(), nil
	case pievent.CompactionStart:
		p.compacting = true
	case pievent.CompactionEnd:
		p.compacting = false
		return p.checkIdle()
	case pievent.AgentSettled:
		return p.checkIdle()
	}
	return exectransport.InteractionUpdate{}, nil
}

// ready opens the task for guidance once, when the brief's run has begun.
func (p *protocol) ready() exectransport.InteractionUpdate {
	if p.phase != starting {
		return exectransport.InteractionUpdate{}
	}
	p.phase = running
	capabilities := taskinteraction.InteractionCapabilities{SupportedModes: []string{p.mode}, Steering: true}
	return exectransport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "ready", TurnID: p.taskID, Capabilities: &capabilities}}}
}

// settled reports whether Pi has nothing left to do as far as its events tell.
// Any later run or compaction takes it back.
func (p *protocol) settled() bool { return p.turns.Settled() && !p.compacting }

// checkIdle asks Pi whether it is idle once it settled and owes no answer. The
// events alone cannot tell that an extension has just started another run.
func (p *protocol) checkIdle() (exectransport.InteractionUpdate, error) {
	if !p.settled() || p.guidance.unanswered() {
		return exectransport.InteractionUpdate{}, nil
	}
	p.stateChecks++
	frame, err := command(stateID, "get_state", "")
	return exectransport.InteractionUpdate{Outbound: [][]byte{frame}}, err
}

func (p *protocol) response(value providerjson.Value) (exectransport.InteractionUpdate, error) {
	fields, err := value.Object("id", "success", "data")
	if err != nil {
		return exectransport.InteractionUpdate{}, invalidOutput(err)
	}
	id, err := streamfield.RequiredString(fields, "id", fieldLimit)
	if err != nil {
		return exectransport.InteractionUpdate{}, invalidOutput(err)
	}
	success, err := streamfield.RequiredBool(fields, "success")
	if err != nil {
		return exectransport.InteractionUpdate{}, invalidOutput(err)
	}
	data := fields["data"]
	switch {
	case strings.HasPrefix(id, steerPrefix):
		return p.steerAnswer(strings.TrimPrefix(id, steerPrefix), success, data)
	case id == identityID && p.phase == identifying && success:
		return p.submitBrief(data)
	case id == briefID && p.phase == submitting:
		return exectransport.InteractionUpdate{}, p.briefAnswer(success, data)
	case id == stateID && p.phase == running && success:
		return p.stateAnswer(data)
	default:
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
}

func (p *protocol) submitBrief(data providerjson.Value) (exectransport.InteractionUpdate, error) {
	state, err := decodeState(data)
	if err != nil {
		return exectransport.InteractionUpdate{}, invalidOutput(err)
	}
	if p.expected.Required && state.session != p.expected.ID {
		return exectransport.InteractionUpdate{}, taskfault.ErrIdentityMismatch
	}
	p.session = state.session
	p.turns.Bind(state.session)
	if p.record != nil {
		if err = p.record(tasksession.SessionIdentity{Provider: picontract.Provider, ConversationID: state.session}); err != nil {
			return exectransport.InteractionUpdate{}, err
		}
	}
	p.phase, p.blocked = submitting, false
	frame, err := command(briefID, "prompt", p.brief)
	p.brief = ""
	return exectransport.InteractionUpdate{Outbound: [][]byte{frame}, Progress: exectransport.ProgressResumed}, err
}

func (p *protocol) briefAnswer(success bool, data providerjson.Value) error {
	if !success {
		return ErrBriefRefused
	}
	disposition, err := decodeDisposition(data)
	if err != nil {
		return ErrBriefUnconfirmed
	}
	switch disposition {
	case dispositionStarted:
		p.phase = starting
		return nil
	case dispositionHandled:
		return ErrBriefHandled
	default:
		return ErrBriefUnconfirmed
	}
}

// stateAnswer ends the run when Pi is idle. Pi answers in event order, so an
// idle answer holds exactly when the events before it settled. While Pi is
// busy, a later settlement asks again.
func (p *protocol) stateAnswer(data providerjson.Value) (exectransport.InteractionUpdate, error) {
	state, err := decodeState(data)
	if err != nil {
		return exectransport.InteractionUpdate{}, invalidOutput(err)
	}
	if state.session != p.session {
		return exectransport.InteractionUpdate{}, taskfault.ErrIdentityMismatch
	}
	p.stateChecks = max(0, p.stateChecks-1)
	if p.staleChecks > 0 {
		p.staleChecks--
		return exectransport.InteractionUpdate{}, nil
	}
	if state.busy || !p.settled() {
		return exectransport.InteractionUpdate{}, nil
	}
	p.phase = finished
	return exectransport.InteractionUpdate{Events: deliveryEvents(p.guidance.unread()), Done: true}, nil
}

type nativeState struct {
	session string
	busy    bool
}

func decodeState(data providerjson.Value) (nativeState, error) {
	fields, err := data.Object("sessionId", "isStreaming", "isCompacting")
	if err != nil {
		return nativeState{}, err
	}
	session, err := streamfield.RequiredString(fields, "sessionId", fieldLimit)
	if err != nil {
		return nativeState{}, err
	}
	if !picontract.ValidSessionID(session) {
		return nativeState{}, errors.New("sessionId is invalid")
	}
	streaming, err := streamfield.RequiredBool(fields, "isStreaming")
	if err != nil {
		return nativeState{}, err
	}
	compacting, err := streamfield.RequiredBool(fields, "isCompacting")
	return nativeState{session: session, busy: streaming || compacting}, err
}

func decodeDisposition(data providerjson.Value) (string, error) {
	fields, err := data.Object("disposition")
	if err != nil {
		return "", err
	}
	return streamfield.RequiredString(fields, "disposition", fieldLimit)
}

// Encode turns guidance into Pi's steer command. Unlike a prompt, steer never
// starts another run and never executes an extension's slash command.
func (p *protocol) Encode(message taskinteraction.InteractionMessage) ([]byte, error) {
	switch {
	case p.phase != running || message.TurnID != p.taskID:
		return nil, taskinteraction.ErrInteractionClosed
	case message.Kind != "steer":
		return nil, taskinteraction.ErrInteractionRequest
	case p.settled():
		return nil, errAlreadySettled
	case p.guidance.full():
		return nil, taskinteraction.ErrInteractionUnavailable
	}
	frame, err := command(steerPrefix+message.ID, "steer", message.Text)
	if err == nil {
		p.guidance.add(message.ID)
	}
	return frame, err
}

func (p *protocol) steerAnswer(messageID string, success bool, data providerjson.Value) (exectransport.InteractionUpdate, error) {
	// The sealed output does not hold the messages, and no result depends on them.
	if p.replay {
		return exectransport.InteractionUpdate{}, recordid.ValidateTaskID(messageID)
	}
	index := p.guidance.find(messageID)
	if index < 0 {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
	deliveries, err := p.judgeSteer(index, success, data)
	if err != nil {
		return exectransport.InteractionUpdate{}, invalidOutput(err)
	}
	update, err := p.checkIdle()
	update.Events = deliveryEvents(deliveries)
	return update, err
}

func (p *protocol) judgeSteer(index int, success bool, data providerjson.Value) ([]taskinteraction.InteractionDelivery, error) {
	if !success {
		return []taskinteraction.InteractionDelivery{p.guidance.refuse(index, reasonRefused)}, nil
	}
	disposition, err := decodeDisposition(data)
	if err != nil {
		return nil, err
	}
	switch disposition {
	case dispositionQueued:
		return p.guidance.accept(index), nil
	case dispositionHandled:
		return []taskinteraction.InteractionDelivery{p.guidance.refuse(index, reasonHandled)}, nil
	default:
		return nil, errors.New("steer disposition is unknown")
	}
}

func (p *protocol) steeringList(value providerjson.Value) (exectransport.InteractionUpdate, error) {
	fields, err := value.Object("steering")
	if err != nil {
		return exectransport.InteractionUpdate{}, invalidOutput(err)
	}
	length := 0
	if err = fields["steering"].Array(func(providerjson.Value) error { length++; return nil }); err != nil {
		return exectransport.InteractionUpdate{}, invalidOutput(err)
	}
	return exectransport.InteractionUpdate{Events: deliveryEvents(p.guidance.observeList(length))}, nil
}

// extensionRequest turns down a question that an extension asks through Pi's
// own dialogs. Delegate never answers for a person, and an unanswered dialog
// can hold Pi forever. Other extension requests only show something.
func (p *protocol) extensionRequest(value providerjson.Value) (exectransport.InteractionUpdate, error) {
	dialog, awaited, err := pievent.DecodeDialog(value)
	if err != nil {
		return exectransport.InteractionUpdate{}, invalidOutput(err)
	}
	if !awaited {
		return exectransport.InteractionUpdate{}, nil
	}
	p.declined = true
	progress := exectransport.ProgressUnchanged
	if p.phase == identifying && !dialog.Timed {
		p.blocked, progress = true, exectransport.ProgressBlocked
	}
	frame, err := json.Marshal(struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		Cancelled bool   `json:"cancelled"`
	}{"extension_ui_response", dialog.ID, true})
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	update := exectransport.InteractionUpdate{Outbound: [][]byte{frame}, Progress: progress}
	if p.stateChecks == 0 {
		return update, nil
	}
	// Done closes the input, so ask again: only an answer to a later question
	// proves that Pi has read this reply.
	p.staleChecks = p.stateChecks
	again, err := p.checkIdle()
	update.Outbound = append(update.Outbound, again.Outbound...)
	return update, err
}

// Complete reports whether the run ended. A Pi that exits by itself after it
// settled, as an extension can ask, ended its run too.
func (p *protocol) Complete() error {
	if p.phase == finished || (p.phase == running && p.settled()) {
		return nil
	}
	return ErrRunIncomplete
}

func deliveryEvents(deliveries []taskinteraction.InteractionDelivery) []taskinteraction.InteractionEvent {
	var events []taskinteraction.InteractionEvent
	for index := range deliveries {
		events = append(events, taskinteraction.InteractionEvent{Kind: "delivery", Delivery: &deliveries[index]})
	}
	return events
}

// invalidOutput quotes the cause, which can name a native event type.
func invalidOutput(cause error) error {
	return fmt.Errorf("pi output was not valid: %q", cause.Error())
}

var _ exectransport.CurrentRecordInteractionProtocol = (*protocol)(nil)
