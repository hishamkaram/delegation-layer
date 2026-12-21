package identity

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"unicode/utf8"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pievent "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/event"
	"github.com/hishamkaram/delegation-layer/internal/provider/pi/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

// NewIdentityObserver builds a bounded observer for Pi's session header. A
// fresh task records the first valid session UUID; continuation records it
// only when it exactly matches the predecessor expectation.
func NewIdentityObserver(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
	if expected.Required {
		if !picontract.ValidSessionID(expected.ID) {
			return nil, errors.New("required Pi session ID is invalid")
		}
	} else if expected.ID != "" {
		return nil, errors.New("unexpected Pi continuation session ID")
	}
	if record == nil {
		return nil, errors.New("nil Pi identity recorder")
	}
	observer := &identityObserver{expected: expected, record: record}
	observer.framer = providerjson.NewJSONLFramer(picontract.MaxEventLineBytes, observer.processLine)
	return observer, nil
}

type identityObserver struct {
	mu          sync.Mutex
	expected    tasksession.SessionExpectation
	record      func(tasksession.SessionIdentity) error
	framer      *providerjson.JSONLFramer
	callbackErr error
	sessionID   string
	seen        bool
	done        bool
	completeErr error
}

// Observe accepts capture chunks while stdout remains live. It retains only
// one bounded JSONL line and never stops the provider capture worker.
func (o *identityObserver) Observe(data []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done {
		return
	}
	o.framer.Feed(data)
}

// ObserveRecord is the current record-aware identity path. It inspects only
// the session header and keeps all provider payloads out of live state.
func (o *identityObserver) ObserveRecord(value providerjson.Value) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done {
		return o.completeErr
	}
	event, err := pievent.DecodeRecord(value, false)
	if err != nil {
		return err
	}
	if event.Type != pievent.Session {
		return nil
	}
	if o.seen {
		return errors.New("multiple Pi session events")
	}
	sessionID, err := streamfield.RequiredString(event.Fields, "id", 128)
	if err != nil || !picontract.ValidSessionID(sessionID) {
		return errors.New("pi session id is invalid")
	}
	o.seen = true
	o.sessionID = sessionID
	if identityMatchesExpectation(o.expected, sessionID) {
		o.callbackErr = o.record(tasksession.SessionIdentity{Provider: picontract.Provider, ConversationID: sessionID})
		if o.callbackErr != nil {
			o.callbackErr = fmt.Errorf("recording Pi session identity: %w", o.callbackErr)
		}
	}
	return o.callbackErr
}

// Complete flushes a final unterminated line and freezes observation. Parser
// semantic faults belong to the sealed output predicate; only an identity
// recorder failure is returned to the execution runner.
func (o *identityObserver) Complete() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done {
		return o.completeErr
	}
	o.framer.Finish()
	o.done = true
	o.completeErr = o.callbackErr
	return o.completeErr
}

func (o *identityObserver) processLine(line []byte) error {
	if len(bytes.TrimSpace(line)) == 0 || !utf8.Valid(line) {
		return errors.New("invalid Pi identity event line")
	}
	event, err := pievent.DecodeHistorical(line)
	if err != nil {
		return fmt.Errorf("invalid Pi identity event: %w", err)
	}
	if event.Type != "session" {
		return nil
	}
	if o.seen {
		return errors.New("multiple Pi session events")
	}
	sessionID, err := pievent.String(event.Fields, "id")
	if err != nil || !picontract.ValidSessionID(sessionID) {
		return errors.New("pi session id is invalid")
	}
	o.seen = true
	o.sessionID = sessionID
	if identityMatchesExpectation(o.expected, sessionID) {
		o.callbackErr = o.record(tasksession.SessionIdentity{Provider: picontract.Provider, ConversationID: sessionID})
		if o.callbackErr != nil {
			o.callbackErr = fmt.Errorf("recording Pi session identity: %w", o.callbackErr)
		}
	}
	return nil
}

func identityMatchesExpectation(expected tasksession.SessionExpectation, sessionID string) bool {
	if !picontract.ValidSessionID(sessionID) {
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
