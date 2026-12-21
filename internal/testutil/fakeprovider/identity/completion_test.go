package identity

import (
	"testing"

	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/testsupport/framefixture"
)

func TestIdentityObserverCompleteFreezesEmptyStream(t *testing.T) {
	calls := 0
	observer, err := NewIdentityObserver(framefixture.TaskID, tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error {
		calls++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if err = observer.Complete(); err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(framefixture.Session(framefixture.TaskID, "conv-1")))
	if err = observer.Complete(); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("identity callbacks after repeated Complete = %d, want 0", calls)
	}
}

func TestIdentityObserverCompleteFreezesPartialFrame(t *testing.T) {
	calls := 0
	observer, err := NewIdentityObserver(framefixture.TaskID, tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error {
		calls++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	partial := framefixture.Session(framefixture.TaskID, "conv-1")
	observer.Observe([]byte(partial[:len(partial)-1]))
	if err = observer.Complete(); err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(framefixture.Session(framefixture.TaskID, "conv-1")))
	if err = observer.Complete(); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("identity callbacks after partial frame = %d, want 0", calls)
	}
}
