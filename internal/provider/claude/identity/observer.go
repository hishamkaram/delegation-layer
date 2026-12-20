package identity

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/config"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	cllegacy "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/legacywire"
	clwire "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

// NewIdentityObserver builds the runner-owned bounded Claude init observer.
// Fresh tasks are bound to the deterministic UUID derived from rootID/taskID;
// continuation tasks are bound to the exact expected session ID.
func NewIdentityObserver(rootID, taskID string, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
	return NewStreamIdentityObserver(clcontract.Provider, rootID, taskID, expected, record)
}

// NewStreamIdentityObserver observes the same Claude protocol under a distinct adapter identity.
func NewStreamIdentityObserver(providerID, rootID, taskID string, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
	if err := config.ValidateProvider(providerID); err != nil {
		return nil, err
	}
	if err := recordid.ValidateRootID(rootID); err != nil {
		return nil, err
	}
	if err := recordid.ValidateTaskID(taskID); err != nil {
		return nil, err
	}
	expectedID, err := ExpectedSessionID(rootID, taskID, expected)
	if err != nil {
		return nil, err
	}
	if record == nil {
		return nil, errors.New("nil Claude identity recorder")
	}
	observer := &identityObserver{
		providerID: providerID,
		expected:   expectedID,
		record:     record,
	}
	observer.framer = providerjson.NewJSONLFramer(clcontract.MaxEventLineBytes, observer.processLine)
	return observer, nil
}

type identityObserver struct {
	providerID  string
	mu          sync.Mutex
	expected    string
	record      func(tasksession.SessionIdentity) error
	framer      *providerjson.JSONLFramer
	callbackErr error
	sessionID   string
	seen        bool
	done        bool
	completeErr error
}

// Observe accepts capture chunks while stdout remains live. It retains only
// one bounded JSONL line and never stops capture after a semantic fault; the
// execution core still needs to drain the native process to EOF.
func (o *identityObserver) Observe(data []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done {
		return
	}
	o.framer.Feed(data)
}

// ObserveRecord is the current record-aware identity path. It validates only
// the session-bearing system/init controls and retains no native record data.
// It reads the advisory projection: an opaque payload with repeated keys
// cannot hide the session identity, while a duplicate selected field still
// stops observation. Completion verdicts stay with the sealed predicate.
func (o *identityObserver) ObserveRecord(value providerjson.Value) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done {
		return o.completeErr
	}
	event, err := clwire.DecodeAdvisory(value)
	if err != nil {
		return err
	}
	return o.observeCurrentRecord(event)
}

func (o *identityObserver) observeCurrentRecord(event clwire.Event) error {
	if rawSession, present := event.Fields["session_id"]; present {
		sessionID, sessionErr := rawSession.String(128)
		if sessionErr != nil || !clcontract.ValidSessionID(sessionID) || sessionID != o.expected {
			return errors.New("claude event session identity conflicts with expected session")
		}
	}
	if event.TypeName != "system" {
		return nil
	}
	subtype, present, err := streamfield.OptionalString(event.Fields, "subtype", 128)
	if err != nil {
		return errors.New("claude system subtype is invalid")
	}
	if !present || subtype != "init" {
		return nil
	}
	sessionID, err := streamfield.RequiredString(event.Fields, "session_id", 128)
	if err != nil || !clcontract.ValidSessionID(sessionID) {
		return errors.New("claude system/init session_id is not a UUID")
	}
	// Native background notification cycles repeat init for the session that
	// was already bound to the expected ID above, so observing it is
	// idempotent. This observer only binds identity; each sealed predicate owns
	// its repeated-init rule: the current advisory revisions compare the
	// session and native permission mode only, the retained scoped and
	// unscoped attributed revisions compare every init field they were sealed
	// with, and the frozen single-result print revisions reject any repeated
	// init. Retained interactive revisions permit a same-session
	// reinitialization before completion.
	if !o.seen {
		o.observeInit(sessionID)
	}
	return o.callbackErr
}

// observeInit records the first validated init exactly once.
func (o *identityObserver) observeInit(sessionID string) {
	o.seen = true
	o.sessionID = sessionID
	if sessionID == o.expected && o.callbackErr == nil {
		o.callbackErr = o.record(tasksession.SessionIdentity{Provider: o.providerID, ConversationID: sessionID})
		if o.callbackErr != nil {
			o.callbackErr = fmt.Errorf("recording Claude session identity: %w", o.callbackErr)
		}
	}
}

// Complete flushes a final unterminated line and freezes observation. The
// callback is deliberately allowed before completion so the runner can retain
// the provider reference even when later evidence rejects publication.
func (o *identityObserver) Complete() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done {
		return o.completeErr
	}
	o.framer.Finish()
	o.done = true
	// Semantic stream faults belong to the sealed-output predicate. Complete
	// reports only callback/storage faults, matching the observer's narrow role
	// and allowing the runner to retain a reference from an otherwise rejected
	// stream.
	o.completeErr = o.callbackErr
	return o.completeErr
}

func (o *identityObserver) processLine(line []byte) error {
	if len(bytes.TrimSpace(line)) == 0 {
		return errors.New("blank Claude identity event line")
	}
	if !utf8.Valid(line) {
		return errors.New("claude identity event line is not valid UTF-8")
	}
	event, err := cllegacy.Decode(line)
	if err != nil {
		return fmt.Errorf("invalid Claude identity event: %w", err)
	}
	if event.TypeName != "system" {
		return nil
	}
	subtype, ok := cllegacy.OptionalString(event.Fields, "subtype")
	if !ok || subtype != "init" {
		return nil
	}
	if o.seen {
		return errors.New("multiple Claude system/init events")
	}
	sessionID, err := cllegacy.RequiredString(event.Fields, "session_id")
	if err != nil {
		return fmt.Errorf("claude system/init session_id: %w", err)
	}
	if !clcontract.ValidSessionID(sessionID) {
		return errors.New("claude system/init session_id is not a UUID")
	}
	o.observeInit(sessionID)
	return nil
}

var (
	_ exectransport.IdentityObserver       = (*identityObserver)(nil)
	_ exectransport.RecordIdentityObserver = (*identityObserver)(nil)
)
