package identity

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"unicode/utf8"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/outputcheck"
	runevent "github.com/hishamkaram/delegation-layer/internal/provider/opencode/runstream/internal/event"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

// NewIdentityObserver builds a runner-owned bounded observer for OpenCode's
// sessionID field. The first valid event records a fresh session; a resumed
// task records only the exact expected session.
func NewIdentityObserver(taskID string, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
	if err := recordid.ValidateTaskID(taskID); err != nil {
		return nil, err
	}
	if expected.Required && !outputcheck.ValidSessionID(expected.ID) {
		return nil, errors.New("required OpenCode session ID is invalid")
	}
	if !expected.Required && expected.ID != "" {
		return nil, errors.New("unexpected OpenCode continuation session ID")
	}
	if record == nil {
		return nil, errors.New("nil OpenCode identity recorder")
	}
	observer := &identityObserver{expected: expected, record: record}
	observer.framer = providerjson.NewJSONLFramer(runevent.MaxLineBytes, observer.processLine)
	return observer, nil
}

type identityObserver struct {
	mu       sync.Mutex
	expected tasksession.SessionExpectation
	record   func(tasksession.SessionIdentity) error
	framer   *providerjson.JSONLFramer
	session  string
	seen     bool
	done     bool
	callback error
}

func (o *identityObserver) Observe(data []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done {
		return
	}
	o.framer.Feed(data)
}

// ObserveRecord is the current record-aware identity path. OpenCode binds
// every event to one exact sessionID; no event payload is retained.
func (o *identityObserver) ObserveRecord(value providerjson.Value) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done {
		return o.callback
	}
	event, err := runevent.DecodeRecord(value)
	if err != nil {
		return err
	}
	sessionID, err := runevent.RecordString(event.Fields, "sessionID", 128)
	if err != nil || !outputcheck.ValidSessionID(sessionID) {
		return errors.New("opencode event sessionID is invalid")
	}
	if o.seen && o.session != sessionID {
		return errors.New("conflicting OpenCode sessionID values")
	}
	if o.seen {
		return nil
	}
	o.seen = true
	o.session = sessionID
	if sessionMatchesExpectation(o.expected, sessionID) {
		o.callback = o.record(tasksession.SessionIdentity{Provider: opconfig.ProviderOpenCodeRun, ConversationID: sessionID})
		if o.callback != nil {
			o.callback = fmt.Errorf("recording OpenCode session identity: %w", o.callback)
		}
	}
	return o.callback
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
		return errors.New("blank OpenCode identity event line")
	}
	if !utf8.Valid(line) {
		return errors.New("OpenCode identity event is not valid UTF-8")
	}
	event, err := runevent.DecodeHistorical(line)
	if err != nil {
		return fmt.Errorf("invalid OpenCode identity event: %w", err)
	}
	sessionID, err := runevent.SessionID(event.Fields)
	if err != nil {
		return err
	}
	if o.seen {
		if o.session != sessionID {
			return errors.New("conflicting OpenCode session identity")
		}
		return nil
	}
	o.seen = true
	o.session = sessionID
	if sessionMatchesExpectation(o.expected, sessionID) {
		o.callback = o.record(tasksession.SessionIdentity{Provider: opconfig.ProviderOpenCodeRun, ConversationID: sessionID})
		if o.callback != nil {
			o.callback = fmt.Errorf("recording OpenCode session identity: %w", o.callback)
		}
	}
	return nil
}

func sessionMatchesExpectation(expected tasksession.SessionExpectation, sessionID string) bool {
	if !outputcheck.ValidSessionID(sessionID) {
		return false
	}
	if expected.Required {
		return expected.ID == sessionID
	}
	return expected.ID == ""
}

var (
	_ exectransport.IdentityObserver       = (*identityObserver)(nil)
	_ exectransport.RecordIdentityObserver = (*identityObserver)(nil)
)
