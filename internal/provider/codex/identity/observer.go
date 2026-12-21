package identity

import (
	"bytes"
	"errors"
	"sync"
	"unicode/utf8"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxevent "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/event"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

// identityObserver buffers one bounded JSONL line and records the first valid,
// expected thread.started identity while capture is live. This observed identity
// is independent of terminal authority: later malformed or conflicting events
// can reject the outcome without erasing the immutable provider reference.
// Complete flushes a final unterminated line and freezes further observation.
type identityObserver struct {
	mu       sync.Mutex
	provider string
	expected tasksession.SessionExpectation
	record   func(tasksession.SessionIdentity) error
	framer   *providerjson.JSONLFramer
	threadID string
	seen     bool
	done     bool
	callback error
}

// NewIdentityObserver builds the runner-owned Codex thread identity observer.
// The task ID binds construction to the task that owns the observer; it is not
// sent to Codex and does not influence the observed thread ID.
func NewIdentityObserver(taskID string, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
	return ForProvider(cxcontract.Provider, taskID, expected, record)
}

func ForProvider(provider, taskID string, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
	if err := recordid.ValidateTaskID(taskID); err != nil {
		return nil, err
	}
	if expected.Required && !cxcontract.ValidThreadID(expected.ID) {
		return nil, errors.New("required codex thread ID is invalid")
	}
	if !expected.Required && expected.ID != "" {
		return nil, errors.New("unexpected codex continuation thread ID")
	}
	if record == nil {
		return nil, errors.New("nil codex identity recorder")
	}
	observer := &identityObserver{provider: provider, expected: expected, record: record}
	observer.framer = providerjson.NewJSONLFramer(cxcontract.MaxEventLineBytes, observer.processLine)
	return observer, nil
}

func (o *identityObserver) Observe(data []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done {
		return
	}
	o.framer.Feed(data)
}

func (o *identityObserver) Complete() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done {
		return o.callback
	}
	o.framer.Finish()
	o.done = true
	return o.callback
}

func (o *identityObserver) processLine(line []byte) error {
	if len(bytes.TrimSpace(line)) == 0 {
		return errors.New("blank codex JSONL event line")
	}
	if !utf8.Valid(line) {
		return errors.New("codex identity event line is not valid UTF-8")
	}
	event, err := cxevent.Decode(line)
	if err != nil {
		return err
	}
	if event.Type != cxevent.ThreadStarted {
		return nil
	}
	threadID, err := cxevent.RequiredString(event.Fields, "thread_id")
	if err != nil || !cxcontract.ValidThreadID(threadID) || o.seen {
		return errors.New("invalid or duplicate thread.started identity")
	}
	o.threadID = threadID
	o.seen = true
	if MatchesExpectation(o.expected, threadID) {
		o.callback = o.record(tasksession.SessionIdentity{Provider: o.provider, ConversationID: threadID})
	}
	return nil
}

var _ exectransport.IdentityObserver = (*identityObserver)(nil)

func MatchesExpectation(expected tasksession.SessionExpectation, threadID string) bool {
	if !cxcontract.ValidThreadID(threadID) {
		return false
	}
	if expected.Required {
		return expected.ID == threadID
	}
	return expected.ID == ""
}
