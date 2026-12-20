package identity

import (
	"errors"
	"testing"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/runstream/internal/eventfixture"
	ocfixture "github.com/hishamkaram/delegation-layer/internal/provider/opencode/testsupport"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

func TestIdentityObserverRecordsFreshSessionAcrossChunkedCapture(t *testing.T) {
	var got []tasksession.SessionIdentity
	observer, err := NewIdentityObserver(ocfixture.TaskID, tasksession.SessionExpectation{}, func(identity tasksession.SessionIdentity) error {
		got = append(got, identity)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	data := []byte(eventfixture.StepStart(ocfixture.Session) + "\n" + eventfixture.Text(ocfixture.Session, "answer"))
	for _, value := range data {
		observer.Observe([]byte{value})
	}
	if err = observer.Complete(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != (tasksession.SessionIdentity{Provider: opconfig.ProviderOpenCodeRun, ConversationID: ocfixture.Session}) {
		t.Fatalf("identity=%+v", got)
	}
	observer.Observe([]byte(eventfixture.Text(ocfixture.Session, "late")))
	if err = observer.Complete(); err != nil || len(got) != 1 {
		t.Fatalf("late observation changed identity=%+v err=%v", got, err)
	}
}

func TestIdentityObserverHonorsExpectedSessionAndRejectsConflicts(t *testing.T) {
	var got []tasksession.SessionIdentity
	observer, err := NewIdentityObserver(ocfixture.TaskID, tasksession.SessionExpectation{Required: true, ID: ocfixture.Session}, func(identity tasksession.SessionIdentity) error {
		got = append(got, identity)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(eventfixture.StepStart(ocfixture.Session)))
	if err = observer.Complete(); err != nil || len(got) != 1 {
		t.Fatalf("expected identity=%+v err=%v", got, err)
	}

	observer, err = NewIdentityObserver(ocfixture.TaskID, tasksession.SessionExpectation{}, func(identity tasksession.SessionIdentity) error {
		got = append(got, identity)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(eventfixture.StepStart(ocfixture.Session) + "\n" + eventfixture.StepStart("ses_other_123")))
	if err = observer.Complete(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("conflicting stream emitted unexpected callback count=%d", len(got))
	}
}

func TestIdentityObserverConstructionValidation(t *testing.T) {
	cases := []struct {
		name     string
		expected tasksession.SessionExpectation
		record   func(tasksession.SessionIdentity) error
	}{
		{name: "invalid task", expected: tasksession.SessionExpectation{}, record: func(tasksession.SessionIdentity) error { return nil }},
		{name: "invalid expected", expected: tasksession.SessionExpectation{Required: true, ID: "latest"}, record: func(tasksession.SessionIdentity) error { return nil }},
		{name: "unexpected fresh id", expected: tasksession.SessionExpectation{ID: ocfixture.Session}, record: func(tasksession.SessionIdentity) error { return nil }},
		{name: "nil recorder", expected: tasksession.SessionExpectation{}, record: nil},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			taskID := ocfixture.TaskID
			if testCase.name == "invalid task" {
				taskID = "invalid"
			}
			if _, err := NewIdentityObserver(taskID, testCase.expected, testCase.record); err == nil {
				t.Fatal("invalid identity observer construction was accepted")
			}
		})
	}

	callbackErr := errors.New("record failed")
	observer, err := NewIdentityObserver(ocfixture.TaskID, tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error { return callbackErr })
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(eventfixture.StepStart(ocfixture.Session)))
	if err = observer.Complete(); !errors.Is(err, callbackErr) {
		t.Fatalf("complete error=%v want=%v", err, callbackErr)
	}
}
