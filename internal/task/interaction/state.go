package interaction

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/dismissal"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/selection"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtime"
)

var (
	ErrInteractionUnavailable = errors.New("task interaction is unavailable")
	ErrInteractionConflict    = prooferr.NewVerdict("interaction message conflicts with existing request")
	ErrInteractionClosed      = prooferr.NewVerdict("task interaction has ended")
	ErrInteractionRequest     = errors.New("interaction request is stale or invalid")
)

// CurrentVersion is the journal version this release's runner declares in its
// ready event. A runner rejects any field added after its own version. A journal
// without a version belongs to a release that had none.
const CurrentVersion = 4

// MaxQuestionBytes bounds the questions of one request as the journal writes
// them. A request within it always fits an interaction with nothing else open.
const MaxQuestionBytes = 3 * controlrecord.MaxControlRecordSize / 16

// ReplyConflictError refuses a reply to a request that already has one.
type ReplyConflictError struct{ RequestID, WinnerMessageID string }

func (e *ReplyConflictError) Error() string {
	return fmt.Sprintf("request %q was already answered by message %s", e.RequestID, e.WinnerMessageID)
}

func (*ReplyConflictError) Unwrap() error { return ErrInteractionConflict }

// InteractionCapabilities describes native interaction, not live readiness.
// Only the runner sets Version, in the ready event.
type InteractionCapabilities struct {
	Version        int      `json:"interaction_version,omitempty"`
	SupportedModes []string `json:"supported_modes,omitempty"`
	Clarification  bool     `json:"clarification"`
	Steering       bool     `json:"steering"`
}

// AcceptsVersion2 reports whether the task's runner can read the fields added in
// journal version 2.
func (c InteractionCapabilities) AcceptsVersion2() bool { return c.Version >= 2 }

// AcceptsVersion3 reports whether the task's runner can read optional questions,
// choice limits and dismissals.
func (c InteractionCapabilities) AcceptsVersion3() bool { return c.Version >= 3 }

// AcceptsVersion4 reports whether the task's runner can read how much output an
// event followed.
func (c InteractionCapabilities) AcceptsVersion4() bool { return c.Version >= 4 }

// readable reports a journal version that this release reads. No release wrote
// version 1.
func (c InteractionCapabilities) readable() bool {
	return c.Version == 0 || c.Version >= 2 && c.Version <= CurrentVersion
}

// InteractionQuestion offers Options, which are answered by their own text, or
// Choices, which are answered by their value. It never offers both.
type InteractionQuestion struct {
	ID       string          `json:"id"`
	Text     string          `json:"text"`
	Options  []string        `json:"options,omitempty"`
	Choices  []choice.Choice `json:"choices,omitempty"`
	Multiple bool            `json:"multiple"`
	FreeText bool            `json:"free_text"`
	// Optional means a reply may leave this question out.
	Optional bool `json:"optional,omitempty"`
	// MinChoices and MaxChoices bound a Multiple question. Zero is no bound.
	MinChoices int `json:"min_choices,omitempty"`
	MaxChoices int `json:"max_choices,omitempty"`
}

func (q InteractionQuestion) limit() selection.Limit {
	return selection.Limit{Min: q.MinChoices, Max: q.MaxChoices}
}

type InteractionRequest struct {
	ID        string                `json:"id"`
	TurnID    string                `json:"turn_id"`
	Questions []InteractionQuestion `json:"questions"`
	Blocking  bool                  `json:"blocking"`
	// Dismissible means a reply may decline or cancel instead of answering.
	Dismissible bool `json:"dismissible,omitempty"`
	// Sequence is the event that asked. Reading the journal sets it; the saved
	// request does not hold it. It tells apart two requests with the same ID.
	Sequence uint64 `json:"-"`
}

// InteractionMessage is immutable once admitted to a task inbox. An empty
// Author means the author is unknown. A reply without an Action answers its
// request; an Action from package dismissal ends the request unanswered.
type InteractionMessage struct {
	Author    string              `json:"author,omitempty"`
	ID        string              `json:"id"`
	Kind      string              `json:"kind"`
	RequestID string              `json:"request_id,omitempty"`
	TurnID    string              `json:"turn_id"`
	Answers   map[string][]string `json:"answers,omitempty"`
	Action    string              `json:"action,omitempty"`
	Text      string              `json:"text,omitempty"`
}

type InteractionDelivery struct {
	MessageID string `json:"message_id"`
	State     string `json:"state"`
	Reason    string `json:"reason,omitempty"`
}

// Final reports whether no later delivery event can change this one.
func (d InteractionDelivery) Final() bool { return d.State == "acknowledged" || d.State == "rejected" }

// Unconfirmed reports whether the message may have reached the provider without
// proof. Some providers never confirm one, so it can stay so after the end.
func (d InteractionDelivery) Unconfirmed() bool { return d.State == "unknown" || d.State == "sent" }

type InteractionEvent struct {
	Deadline     string                   `json:"deadline,omitempty"`
	Sequence     uint64                   `json:"sequence"`
	Kind         string                   `json:"kind"`
	TurnID       string                   `json:"turn_id,omitempty"`
	Request      *InteractionRequest      `json:"request,omitempty"`
	RequestID    string                   `json:"request_id,omitempty"`
	Message      *InteractionMessage      `json:"message,omitempty"`
	Delivery     *InteractionDelivery     `json:"delivery,omitempty"`
	Capabilities *InteractionCapabilities `json:"capabilities,omitempty"`
	// StdoutBytes is how much stdout was captured when the event was saved. It
	// orders events and output for a reader and proves nothing. A runner that
	// does not accept version 4 leaves it out.
	StdoutBytes *int64 `json:"stdout_bytes,omitempty"`
}

// InteractionState is derived from the journal and never saved.
// UnansweredRequests were still open when the interaction ended.
type InteractionState struct {
	Deadline           string                  `json:"deadline,omitempty"`
	Capabilities       InteractionCapabilities `json:"capabilities"`
	TurnID             string                  `json:"turn_id,omitempty"`
	PendingRequests    []InteractionRequest    `json:"pending_requests"`
	UnansweredRequests []InteractionRequest    `json:"unanswered_requests,omitempty"`
	Deliveries         []InteractionDelivery   `json:"deliveries"`
	Cursor             uint64                  `json:"cursor"`
	Closed             bool                    `json:"closed"`
}

// Ended returns the state once no request can be answered and no queued message
// can be delivered. An unanswered request may still have a reply that was sent
// and never confirmed; its delivery shows that. A journal of the previous
// release keeps the output it had, without unanswered requests.
func Ended(state InteractionState) InteractionState {
	state.Closed = true
	if state.Capabilities.AcceptsVersion2() {
		state.UnansweredRequests = state.PendingRequests
	}
	state.PendingRequests = []InteractionRequest{}
	state.Deliveries = slices.Clone(state.Deliveries)
	for index := range state.Deliveries {
		if state.Deliveries[index].State == "queued" {
			state.Deliveries[index].State = "rejected"
			state.Deliveries[index].Reason = "task interaction ended before delivery"
		}
	}
	return state
}

// ApplyInteractionEvent reconstructs observation from the durable journal.
func ApplyInteractionEvent(state *InteractionState, event InteractionEvent) error {
	if event.Sequence != state.Cursor+1 {
		return task.ErrEvidenceFault
	}
	if state.Closed {
		return ErrInteractionClosed
	}
	if err := applyInteractionEvent(state, event); err != nil {
		return err
	}
	if event.StdoutBytes != nil && (*event.StdoutBytes < 0 || !state.Capabilities.AcceptsVersion4()) {
		return ErrInteractionRequest
	}
	state.Cursor = event.Sequence
	return nil
}

func applyInteractionEvent(state *InteractionState, event InteractionEvent) error {
	switch event.Kind {
	case "ready":
		return applyInteractionReady(state, event)
	case "request":
		return applyInteractionRequest(state, event)
	case "resolved":
		if !slices.ContainsFunc(state.PendingRequests, func(r InteractionRequest) bool { return r.ID == event.RequestID }) {
			return ErrInteractionRequest
		}
		state.PendingRequests = slices.DeleteFunc(state.PendingRequests, func(r InteractionRequest) bool { return r.ID == event.RequestID })
	case "message":
		return applyInteractionMessage(state, event.Message)
	case "delivery":
		return applyInteractionDelivery(state, event.Delivery)
	case "closed":
		*state = Ended(*state)
	default:
		return ErrInteractionRequest
	}
	return nil
}

func applyInteractionReady(state *InteractionState, event InteractionEvent) error {
	if event.TurnID == "" || event.Capabilities == nil || state.TurnID != "" {
		return ErrInteractionConflict
	}
	if !event.Capabilities.readable() {
		return fmt.Errorf("%w: interaction version %d", recordfault.ErrUnsupportedSchema, event.Capabilities.Version)
	}
	if event.Deadline != "" {
		if err := recordtime.Validate(event.Deadline); err != nil {
			return err
		}
	}
	state.TurnID, state.Capabilities = event.TurnID, *event.Capabilities
	state.Deadline = event.Deadline
	return nil
}

func applyInteractionRequest(state *InteractionState, event InteractionEvent) error {
	request := event.Request
	if request == nil || request.ID == "" || request.TurnID == "" || request.TurnID != state.TurnID || !state.Capabilities.Clarification {
		return ErrInteractionRequest
	}
	if slices.ContainsFunc(state.PendingRequests, func(r InteractionRequest) bool { return r.ID == request.ID }) {
		return ErrInteractionConflict
	}
	if request.Dismissible && !state.Capabilities.AcceptsVersion3() {
		return ErrInteractionRequest
	}
	if err := validateInteractionQuestions(request.Questions, state.Capabilities); err != nil {
		return err
	}
	asked := *request
	asked.Sequence = event.Sequence
	state.PendingRequests = append(state.PendingRequests, asked)
	return nil
}

func validateInteractionQuestions(questions []InteractionQuestion, capabilities InteractionCapabilities) error {
	if len(questions) == 0 {
		return ErrInteractionRequest
	}
	seen := make(map[string]bool, len(questions))
	for _, question := range questions {
		if !recordtext.Nonblank(question.ID) || seen[question.ID] || !recordtext.Nonblank(question.Text) || !utf8.ValidString(question.Text) {
			return ErrInteractionRequest
		}
		if err := validateInteractionOptions(question, capabilities); err != nil {
			return err
		}
		if (question.Optional || question.limit() != selection.Limit{}) && !capabilities.AcceptsVersion3() {
			return ErrInteractionRequest
		}
		if err := question.limit().Validate(question.Multiple, question.FreeText, len(question.Options)+len(question.Choices)); err != nil {
			return fmt.Errorf("%w: question %s: %w", ErrInteractionRequest, question.ID, err)
		}
		seen[question.ID] = true
	}
	return nil
}

func validateInteractionOptions(question InteractionQuestion, capabilities InteractionCapabilities) error {
	if len(question.Choices) == 0 {
		if len(question.Options) == 0 && !question.FreeText {
			return ErrInteractionRequest
		}
		return nil
	}
	if len(question.Options) != 0 || !capabilities.AcceptsVersion2() {
		return ErrInteractionRequest
	}
	if err := choice.Validate(question.Choices); err != nil {
		return fmt.Errorf("%w: question %s: %w", ErrInteractionRequest, question.ID, err)
	}
	return nil
}

func applyInteractionMessage(state *InteractionState, message *InteractionMessage) error {
	if message == nil {
		return ErrInteractionRequest
	}
	if slices.ContainsFunc(state.Deliveries, func(d InteractionDelivery) bool { return d.MessageID == message.ID }) {
		return ErrInteractionConflict
	}
	if err := ValidateInteractionMessage(*message, *state); err != nil {
		return err
	}
	state.Deliveries = append(state.Deliveries, InteractionDelivery{MessageID: message.ID, State: "queued"})
	return nil
}

func applyInteractionDelivery(state *InteractionState, delivery *InteractionDelivery) error {
	if delivery == nil {
		return ErrInteractionRequest
	}
	for index, previous := range state.Deliveries {
		if previous.MessageID != delivery.MessageID {
			continue
		}
		if !validInteractionDelivery(previous.State, delivery.State) {
			return ErrInteractionConflict
		}
		state.Deliveries[index] = *delivery
		return nil
	}
	return ErrInteractionRequest
}

func validInteractionDelivery(previous, next string) bool {
	switch previous {
	case "queued":
		return next == "unknown" || next == "rejected"
	case "unknown":
		return next == "sent" || next == "acknowledged" || next == "rejected"
	case "sent":
		return next == "acknowledged" || next == "rejected"
	default:
		return false
	}
}

func ValidateInteractionMessage(message InteractionMessage, state InteractionState) error {
	if err := recordid.ValidateTaskID(message.ID); err != nil {
		return err
	}
	if state.Closed {
		return ErrInteractionClosed
	}
	if state.TurnID == "" {
		return &UnavailableError{Reason: NotReady}
	}
	if message.TurnID != state.TurnID {
		return ErrInteractionUnavailable
	}
	if err := author.Validate(message.Author); err != nil {
		return fmt.Errorf("%w: %w", ErrInteractionRequest, err)
	}
	if message.Author != "" && !state.Capabilities.AcceptsVersion2() {
		return ErrInteractionRequest
	}
	switch message.Kind {
	case "steer":
		return validateInteractionSteer(message, state)
	case "reply":
		if reason := state.Refuses(message.Kind); reason != "" {
			return &UnavailableError{Reason: reason}
		}
		if message.Text != "" {
			return ErrInteractionRequest
		}
		for _, request := range state.PendingRequests {
			if request.ID == message.RequestID {
				return validateInteractionReply(message, request, state.Capabilities)
			}
		}
		return ErrInteractionRequest
	default:
		return ErrInteractionRequest
	}
}

func validateInteractionReply(message InteractionMessage, request InteractionRequest, capabilities InteractionCapabilities) error {
	if message.Action == "" {
		return validateInteractionAnswers(message.Answers, request.Questions, capabilities)
	}
	if err := dismissal.Validate(message.Action, request.Dismissible, len(message.Answers)); err != nil {
		return fmt.Errorf("%w: request %s: %w", ErrInteractionRequest, request.ID, err)
	}
	return nil
}

func validateInteractionAnswers(answers map[string][]string, questions []InteractionQuestion, capabilities InteractionCapabilities) error {
	answered := 0
	for _, question := range questions {
		values, present := answers[question.ID]
		if !present && question.Optional {
			continue
		}
		if !present {
			return mismatchedAnswer(question)
		}
		// Earlier releases saved repeated values, and their journals stay readable.
		if err := question.accepts(values, capabilities.AcceptsVersion3()); err != nil {
			return err
		}
		answered++
	}
	if answered != len(answers) {
		return fmt.Errorf("%w: %w: unknown question", ErrInteractionRequest, selection.ErrMismatch)
	}
	return nil
}

// Accepts says why these values do not answer the question.
func (q InteractionQuestion) Accepts(values []string) error { return q.accepts(values, true) }

func (q InteractionQuestion) accepts(values []string, distinct bool) error {
	if !q.limit().Allows(q.Multiple, len(values)) {
		return mismatchedAnswer(q)
	}
	for index, value := range values {
		if err := validateInteractionAnswer(value, q); err != nil {
			return err
		}
		if distinct && slices.Contains(values[:index], value) {
			return mismatchedAnswer(q)
		}
	}
	return nil
}

func mismatchedAnswer(question InteractionQuestion) error {
	return fmt.Errorf("%w: question %s: %w", ErrInteractionRequest, question.ID, selection.ErrMismatch)
}

func validateInteractionAnswer(value string, question InteractionQuestion) error {
	offered, err := choice.Match(question.Choices, value)
	if err != nil {
		return fmt.Errorf("%w: answer for %s: %w", ErrInteractionRequest, question.ID, err)
	}
	offered = offered || slices.Contains(question.Options, value)
	if strings.TrimSpace(value) == "" || !utf8.ValidString(value) || (!question.FreeText && !offered) {
		return mismatchedAnswer(question)
	}
	return nil
}

func validateInteractionSteer(message InteractionMessage, state InteractionState) error {
	if reason := state.Refuses(message.Kind); reason != "" {
		return &UnavailableError{Reason: reason}
	}
	if strings.TrimSpace(message.Text) == "" || len(message.Text) > task.MaxBriefSize || !utf8.ValidString(message.Text) || message.RequestID != "" || message.Action != "" || len(message.Answers) != 0 {
		return ErrInteractionRequest
	}
	return nil
}
