package identity

import (
	"errors"
	"testing"

	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

func TestIdentityObserverRecordsFreshSessionFromChunkedHeader(t *testing.T) {
	var recorded []tasksession.SessionIdentity
	observer, err := NewIdentityObserver(tasksession.SessionExpectation{}, func(identity tasksession.SessionIdentity) error {
		recorded = append(recorded, identity)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	data := pifixture.SessionLine(pifixture.UUID) + "\n{\"type\":\"agent_start\"}"
	for index := range data {
		observer.Observe([]byte{data[index]})
	}
	if err := observer.Complete(); err != nil {
		t.Fatal(err)
	}
	if len(recorded) != 1 || recorded[0] != (tasksession.SessionIdentity{Provider: picontract.Provider, ConversationID: pifixture.UUID}) {
		t.Fatalf("recorded=%+v", recorded)
	}
}

func TestIdentityObserverRequiresExactContinuation(t *testing.T) {
	called := false
	observer, err := NewIdentityObserver(tasksession.SessionExpectation{Required: true, ID: pifixture.UUID}, func(tasksession.SessionIdentity) error {
		called = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(pifixture.SessionLine("123e4567-e89b-12d3-a456-426614174001")))
	if err := observer.Complete(); err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("recorded a nonmatching continuation")
	}
}

func TestIdentityObserverPropagatesRecorderFailure(t *testing.T) {
	want := errors.New("record failed")
	observer, err := NewIdentityObserver(tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error { return want })
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(pifixture.SessionLine(pifixture.UUID)))
	if err := observer.Complete(); !errors.Is(err, want) {
		t.Fatalf("complete error=%v", err)
	}
}

func TestIdentityObserverRejectsInvalidConstruction(t *testing.T) {
	for name, expected := range map[string]tasksession.SessionExpectation{
		"bad required ID":        {Required: true, ID: "latest"},
		"unexpected optional ID": {ID: pifixture.UUID},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewIdentityObserver(expected, func(tasksession.SessionIdentity) error { return nil }); err == nil {
				t.Fatal("invalid expectation accepted")
			}
		})
	}
	if _, err := NewIdentityObserver(tasksession.SessionExpectation{}, nil); err == nil {
		t.Fatal("nil recorder accepted")
	}
}
