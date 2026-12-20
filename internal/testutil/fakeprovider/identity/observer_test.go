package identity

import (
	"errors"
	"sync"
	"testing"

	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/testsupport/framefixture"
)

func TestIdentityObserverReportsOneLateSessionAndDrainsAfterFault(t *testing.T) {
	var mu sync.Mutex
	var got []tasksession.SessionIdentity
	observer, err := NewIdentityObserver(framefixture.TaskID, tasksession.SessionExpectation{Required: true, ID: "conv-1"}, func(identity tasksession.SessionIdentity) error {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, identity)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	stdout := framefixture.Answer(framefixture.TaskID, "before session") + framefixture.Session(framefixture.TaskID, "conv-1") + framefixture.Result(framefixture.TaskID, "conv-1", true) + framefixture.Session(framefixture.TaskID, "conv-1")
	for _, chunk := range splitBytes([]byte(stdout), 3) {
		observer.Observe(chunk)
	}
	if err = observer.Complete(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0] != (tasksession.SessionIdentity{Provider: fakeprovider.Provider, ConversationID: "conv-1"}) {
		t.Fatalf("identities = %+v", got)
	}
}

func TestIdentityObserverCallbackErrorIsReportedOnce(t *testing.T) {
	callbackErr := errors.New("identity storage failed")
	calls := 0
	observer, err := NewIdentityObserver(framefixture.TaskID, tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error {
		calls++
		return callbackErr
	})
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(framefixture.Session(framefixture.TaskID, "conv-1")))
	observer.Observe([]byte(framefixture.Session(framefixture.TaskID, "conv-1")))
	if err = observer.Complete(); !errors.Is(err, callbackErr) {
		t.Fatalf("complete error=%v", err)
	}
	if calls != 1 {
		t.Fatalf("callback calls=%d, want 1", calls)
	}
	if err = observer.Complete(); !errors.Is(err, callbackErr) {
		t.Fatalf("second complete error=%v", err)
	}
}

func TestIdentityObserverDoesNotGuessFromResultOrReplaceIdentity(t *testing.T) {
	var got []tasksession.SessionIdentity
	observer, err := NewIdentityObserver(framefixture.TaskID, tasksession.SessionExpectation{}, func(identity tasksession.SessionIdentity) error {
		got = append(got, identity)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(framefixture.Result(framefixture.TaskID, "conv-1", true)))
	observer.Observe([]byte(framefixture.Session(framefixture.TaskID, "conv-1")))
	if err = observer.Complete(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("result-only identity callback = %+v", got)
	}

	observer, err = NewIdentityObserver(framefixture.TaskID, tasksession.SessionExpectation{}, func(identity tasksession.SessionIdentity) error {
		got = append(got, identity)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(framefixture.Session(framefixture.TaskID, "first")))
	observer.Observe([]byte(framefixture.Session(framefixture.TaskID, "second")))
	if err = observer.Complete(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ConversationID != "first" {
		t.Fatalf("conflicting identities = %+v", got)
	}
}

func TestIdentityObserverRejectsInvalidConstructionAndSourcePrefix(t *testing.T) {
	if _, err := NewIdentityObserver("bad", tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error { return nil }); err == nil {
		t.Fatal("invalid task ID accepted")
	}
	if _, err := NewIdentityObserver(framefixture.TaskID, tasksession.SessionExpectation{Required: true, ID: "bad/id"}, func(tasksession.SessionIdentity) error { return nil }); err == nil {
		t.Fatal("invalid required session accepted")
	}
	if _, err := NewIdentityObserver(framefixture.TaskID, tasksession.SessionExpectation{}, nil); err == nil {
		t.Fatal("nil recorder accepted")
	}

	called := false
	observer, err := NewIdentityObserver(framefixture.TaskID, tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error {
		called = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(`{"type":"session","task_id":"` + framefixture.TaskID + `","session_id":"conv-1"}`))
	if err = observer.Complete(); err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("unterminated session invoked callback")
	}
}

func splitBytes(data []byte, size int) [][]byte {
	result := make([][]byte, 0, (len(data)+size-1)/size)
	for len(data) > 0 {
		n := size
		if n > len(data) {
			n = len(data)
		}
		result = append(result, append([]byte(nil), data[:n]...))
		data = data[n:]
	}
	return result
}
