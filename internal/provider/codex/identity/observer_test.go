package identity

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxfixture "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/evidencefixture"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

func TestIdentityObserverReportsOneThreadDuringChunkedCapture(t *testing.T) {
	var got []tasksession.SessionIdentity
	observer, err := NewIdentityObserver(cxfixture.TaskID, tasksession.SessionExpectation{}, func(identity tasksession.SessionIdentity) error {
		got = append(got, identity)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	data := []byte(cxfixture.ThreadStarted() + "\n{" + `"type":"turn.started"}`)
	for _, byteValue := range data {
		observer.Observe([]byte{byteValue})
	}
	if len(got) != 1 || got[0] != (tasksession.SessionIdentity{Provider: cxcontract.Provider, ConversationID: cxfixture.ThreadID}) {
		t.Fatalf("identity was not reported at thread.started=%+v", got)
	}
	if err = observer.Complete(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != (tasksession.SessionIdentity{Provider: cxcontract.Provider, ConversationID: cxfixture.ThreadID}) {
		t.Fatalf("identities=%+v", got)
	}
	observer.Observe([]byte(`{"type":"thread.started","thread_id":"123e4567-e89b-12d3-a456-426614174001"}`))
	if err = observer.Complete(); err != nil || len(got) != 1 {
		t.Fatalf("late observation changed identity=%+v err=%v", got, err)
	}
}

func TestReviewIdentityObserverRecordsReviewProvider(t *testing.T) {
	var got []tasksession.SessionIdentity
	observer, err := ForProvider(cxcontract.ReviewProvider, cxfixture.TaskID, tasksession.SessionExpectation{}, func(identity tasksession.SessionIdentity) error {
		got = append(got, identity)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	record := []byte(cxfixture.ThreadStarted() + "\n")
	current, ok := observer.(exectransport.RecordIdentityObserver)
	if !ok {
		t.Fatal("identity observer does not support current record capture")
	}
	semanticErr, readErr := providerjson.ReadRecords(bytes.NewReader(record), func(value providerjson.Value, _ uint64) error {
		return current.ObserveRecord(value)
	})
	if err = errors.Join(semanticErr, readErr); err != nil {
		t.Fatal(err)
	}
	if err = observer.Complete(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Provider != cxcontract.ReviewProvider || got[0].ConversationID != cxfixture.ThreadID {
		t.Fatalf("identity=%+v", got)
	}
}

func TestIdentityObserverDoesNotPersistPartialOrMalformedIdentity(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{name: "partial", data: []byte(`{"type":"thread.started","thread_id":"` + cxfixture.ThreadID[:12])},
		{name: "malformed", data: []byte(`{"type":"thread.started","thread_id":"` + cxfixture.ThreadID + `\q"}`)},
		{name: "invalid UTF-8", data: []byte{0xff}},
		{name: "blank line", data: []byte("\n" + cxfixture.ThreadStarted())},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			called := false
			observer, err := NewIdentityObserver(cxfixture.TaskID, tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error {
				called = true
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			observer.Observe(testCase.data)
			if err = observer.Complete(); err != nil {
				t.Fatal(err)
			}
			if called {
				t.Fatal("invalid or conflicting stream persisted an identity")
			}
		})
	}
}

func TestIdentityObserverKeepsTheFirstThreadIdentity(t *testing.T) {
	var got []tasksession.SessionIdentity
	observer, err := NewIdentityObserver(cxfixture.TaskID, tasksession.SessionExpectation{}, func(identity tasksession.SessionIdentity) error {
		got = append(got, identity)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(cxfixture.ThreadStarted() + "\n" + `{"type":"thread.started","thread_id":"123e4567-e89b-12d3-a456-426614174001"}`))
	if err = observer.Complete(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ConversationID != cxfixture.ThreadID {
		t.Fatalf("identities=%+v", got)
	}
}

func TestIdentityObserverHonorsExpectedThreadAndCallbackError(t *testing.T) {
	wrong := "123e4567-e89b-12d3-a456-426614174001"
	called := false
	observer, err := NewIdentityObserver(cxfixture.TaskID, tasksession.SessionExpectation{Required: true, ID: wrong}, func(tasksession.SessionIdentity) error {
		called = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(cxfixture.ThreadStarted()))
	if err = observer.Complete(); err != nil || called {
		t.Fatalf("wrong expected identity called=%v err=%v", called, err)
	}

	callbackErr := errors.New("record failed")
	observer, err = NewIdentityObserver(cxfixture.TaskID, tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error { return callbackErr })
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(cxfixture.ThreadStarted()))
	if err = observer.Complete(); !errors.Is(err, callbackErr) {
		t.Fatalf("complete error=%v want=%v", err, callbackErr)
	}
	if err = observer.Complete(); !errors.Is(err, callbackErr) {
		t.Fatalf("repeated complete error=%v want=%v", err, callbackErr)
	}
}

func TestIdentityObserverConstructionRejectsInvalidInputs(t *testing.T) {
	if _, err := NewIdentityObserver("bad", tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error { return nil }); err == nil {
		t.Fatal("invalid task ID accepted")
	}
	if _, err := NewIdentityObserver(cxfixture.TaskID, tasksession.SessionExpectation{Required: true, ID: "bad"}, func(tasksession.SessionIdentity) error { return nil }); err == nil {
		t.Fatal("invalid expected thread accepted")
	}
	if _, err := NewIdentityObserver(cxfixture.TaskID, tasksession.SessionExpectation{ID: cxfixture.ThreadID}, func(tasksession.SessionIdentity) error { return nil }); err == nil {
		t.Fatal("fresh task with continuation ID accepted")
	}
	if _, err := NewIdentityObserver(cxfixture.TaskID, tasksession.SessionExpectation{}, nil); err == nil {
		t.Fatal("nil recorder accepted")
	}
}

func TestCurrentRecordIdentityAcceptsLargeOpaqueRecordWithoutLineCap(t *testing.T) {
	opaque := strings.Repeat("z", controlrecord.MaxControlRecordSize+2048)
	line := []byte(fmt.Sprintf(`{"type":"thread.started","thread_id":%q,"id":"a","id":"b","payload":%q}`, cxfixture.ThreadID, opaque))
	observer, err := NewIdentityObserver(cxfixture.TaskID, tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	recordObserver, ok := observer.(interface {
		ObserveRecord(providerjson.Value) error
	})
	if !ok {
		t.Fatal("Codex identity observer does not expose record path")
	}
	reader := bytes.NewReader(line)
	if err = recordObserver.ObserveRecord(providerjson.Value{Reader: reader, End: int64(len(line))}); err != nil {
		t.Fatal(err)
	}
	if err = observer.Complete(); err != nil {
		t.Fatal(err)
	}
}

func TestCurrentRecordIdentityRejectsDuplicateAuthorityAndRemembersFault(t *testing.T) {
	observer, err := NewIdentityObserver(cxfixture.TaskID, tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	recordObserver, ok := observer.(interface {
		ObserveRecord(providerjson.Value) error
	})
	if !ok {
		t.Fatal("Codex identity observer does not expose record path")
	}
	line := []byte(fmt.Sprintf(`{"type":"thread.started","thread_id":%q,"thread_id":%q}`, cxfixture.ThreadID, cxfixture.ThreadID))
	reader := bytes.NewReader(line)
	if err = recordObserver.ObserveRecord(providerjson.Value{Reader: reader, End: int64(len(line))}); err == nil {
		t.Fatal("duplicate identity authority accepted")
	}
	if completeErr := observer.Complete(); completeErr != nil {
		t.Fatalf("semantic identity fault became an operational completion error: %v", completeErr)
	}
}

func TestCurrentRecordIdentityMismatchRemainsSealedPredicateEvidence(t *testing.T) {
	wrong := "123e4567-e89b-12d3-a456-426614174001"
	called := false
	observer, err := NewIdentityObserver(cxfixture.TaskID, tasksession.SessionExpectation{Required: true, ID: wrong}, func(tasksession.SessionIdentity) error {
		called = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	recordObserver, ok := observer.(interface {
		ObserveRecord(providerjson.Value) error
	})
	if !ok {
		t.Fatal("Codex identity observer does not expose record path")
	}
	line := []byte(cxfixture.ThreadStarted())
	if err = recordObserver.ObserveRecord(providerjson.Value{Reader: bytes.NewReader(line), End: int64(len(line))}); err != nil {
		t.Fatalf("identity mismatch became an operational record error: %v", err)
	}
	if err = observer.Complete(); err != nil {
		t.Fatalf("identity mismatch became an operational completion error: %v", err)
	}
	if called {
		t.Fatal("mismatched identity was persisted")
	}
}
