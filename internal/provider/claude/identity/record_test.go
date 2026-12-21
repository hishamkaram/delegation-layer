package identity_test

import (
	"errors"
	"testing"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clidentityfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/identityfixture"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	clstreamfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/streamfixture"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

func TestRecordIdentityObserverRecordsRepeatedSameSessionInitOnce(t *testing.T) {
	var got []tasksession.SessionIdentity
	observer := clidentityfixture.New(t, func(identity tasksession.SessionIdentity) error {
		got = append(got, identity)
		return nil
	})
	for _, line := range clstreamfixture.NativeFollowUpTrace() {
		if err := clidentityfixture.Observe(observer, line); err != nil {
			t.Fatalf("observe record: %v", err)
		}
	}
	if err := clidentityfixture.Observe(observer, clstreamfixture.WriteInitLine("123e4567-e89b-12d3-a456-426614174001")); err == nil {
		t.Fatal("conflicting repeated init was accepted")
	}
	if err := observer.Complete(); err != nil || len(got) != 1 || got[0] != (tasksession.SessionIdentity{Provider: clcontract.Provider, ConversationID: clsessionfixture.UUID}) {
		t.Fatalf("identities=%+v err=%v", got, err)
	}
}

func TestRecordIdentityObserverKeepsRecorderFailureOperational(t *testing.T) {
	recorderErr := errors.New("session store unavailable")
	calls := 0
	observer := clidentityfixture.New(t, func(tasksession.SessionIdentity) error {
		calls++
		return recorderErr
	})
	if err := clidentityfixture.Observe(observer, clstreamfixture.WriteInitLine(clsessionfixture.UUID)); !errors.Is(err, recorderErr) {
		t.Fatalf("first init error=%v", err)
	}
	if err := clidentityfixture.Observe(observer, clstreamfixture.WriteInitLine(clsessionfixture.UUID)); !errors.Is(err, recorderErr) {
		t.Fatalf("repeated init hid the recorder failure: %v", err)
	}
	if err := observer.Complete(); !errors.Is(err, recorderErr) || calls != 1 {
		t.Fatalf("complete=%v calls=%d", err, calls)
	}
}
