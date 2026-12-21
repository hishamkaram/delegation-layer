package identity

import (
	"bytes"
	"errors"
	"testing"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	clstreamfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/streamfixture"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

func TestIdentityObserverReportsExpectedInitDuringChunkedCapture(t *testing.T) {
	fresh, err := FreshSessionID(clsessionfixture.RootID, clsessionfixture.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	var got []tasksession.SessionIdentity
	observer, err := NewIdentityObserver(clsessionfixture.RootID, clsessionfixture.TaskID, tasksession.SessionExpectation{}, func(identity tasksession.SessionIdentity) error {
		got = append(got, identity)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	data := []byte(clstreamfixture.InitLine(fresh) + "\n{" + `"type":"assistant"}`)
	for _, byteValue := range data {
		observer.Observe([]byte{byteValue})
	}
	if len(got) != 1 || got[0] != (tasksession.SessionIdentity{Provider: clcontract.Provider, ConversationID: fresh}) {
		t.Fatalf("identity was not reported at system/init=%+v", got)
	}
	if err := observer.Complete(); err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(clstreamfixture.InitLine(fresh)))
	if err := observer.Complete(); err != nil || len(got) != 1 {
		t.Fatalf("late observation changed identity=%+v err=%v", got, err)
	}
}

func TestIdentityObserverAcceptsWorkspaceWriteInit(t *testing.T) {
	var got []tasksession.SessionIdentity
	observer, err := NewIdentityObserver(clsessionfixture.RootID, clsessionfixture.TaskID, tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}, func(identity tasksession.SessionIdentity) error {
		got = append(got, identity)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(clstreamfixture.WriteInitLine(clsessionfixture.UUID)))
	if err := observer.Complete(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != (tasksession.SessionIdentity{Provider: clcontract.Provider, ConversationID: clsessionfixture.UUID}) {
		t.Fatalf("workspace-write identity was not recorded: %+v", got)
	}
}

func TestIdentityObserverDoesNotRecordMalformedOrWrongIdentity(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{name: "partial", data: []byte(`{"type":"system","subtype":"init","session_id":"` + clsessionfixture.UUID[:12])},
		{name: "malformed", data: []byte(`{"type":"system","subtype":"init","session_id":"` + clsessionfixture.UUID + `\q"}`)},
		{name: "invalid UTF-8", data: []byte{0xff}},
		{name: "blank line", data: []byte("\n" + clstreamfixture.InitLine(clsessionfixture.UUID))},
		{name: "oversized", data: append(bytes.Repeat([]byte{'x'}, clcontract.MaxEventLineBytes+1), '\n')},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			called := false
			observer, err := NewIdentityObserver(clsessionfixture.RootID, clsessionfixture.TaskID, tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}, func(tasksession.SessionIdentity) error {
				called = true
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			observer.Observe(testCase.data)
			if err := observer.Complete(); err != nil {
				t.Fatal(err)
			}
			if called {
				t.Fatal("invalid identity was recorded")
			}
		})
	}
}

func TestIdentityObserverHonorsExpectationAndCallbackError(t *testing.T) {
	fresh, err := FreshSessionID(clsessionfixture.RootID, clsessionfixture.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	observer, err := NewIdentityObserver(clsessionfixture.RootID, clsessionfixture.TaskID, tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}, func(tasksession.SessionIdentity) error {
		called = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(clstreamfixture.InitLine(fresh)))
	completeErr := observer.Complete()
	if completeErr != nil || called {
		t.Fatalf("wrong expected identity called=%v err=%v", called, completeErr)
	}

	callbackErr := errors.New("record failed")
	observer, err = NewIdentityObserver(clsessionfixture.RootID, clsessionfixture.TaskID, tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error { return callbackErr })
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(clstreamfixture.InitLine(fresh)))
	completeErr = observer.Complete()
	if !errors.Is(completeErr, callbackErr) {
		t.Fatalf("complete error=%v want=%v", completeErr, callbackErr)
	}
	if err := observer.Complete(); !errors.Is(err, callbackErr) {
		t.Fatalf("repeated complete error=%v want=%v", err, callbackErr)
	}
}

func TestIdentityObserverConstructionRejectsInvalidInputs(t *testing.T) {
	recorder := func(tasksession.SessionIdentity) error { return nil }
	for name, args := range map[string]struct {
		root     string
		taskID   string
		expect   tasksession.SessionExpectation
		recorder func(tasksession.SessionIdentity) error
	}{
		"root":        {root: "bad", taskID: clsessionfixture.TaskID, recorder: recorder},
		"task":        {root: clsessionfixture.RootID, taskID: "bad", recorder: recorder},
		"session":     {root: clsessionfixture.RootID, taskID: clsessionfixture.TaskID, expect: tasksession.SessionExpectation{Required: true, ID: "bad"}, recorder: recorder},
		"fresh alias": {root: clsessionfixture.RootID, taskID: clsessionfixture.TaskID, expect: tasksession.SessionExpectation{ID: clsessionfixture.UUID}, recorder: recorder},
		"recorder":    {root: clsessionfixture.RootID, taskID: clsessionfixture.TaskID},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewIdentityObserver(args.root, args.taskID, args.expect, args.recorder); err == nil {
				t.Fatal("invalid observer inputs accepted")
			}
		})
	}
}
