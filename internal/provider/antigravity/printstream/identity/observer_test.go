package identity

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	printfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/fixture"
	agyfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/testsupport"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

func TestIdentityObserverDecodesEscapedKeyAndConversationIDAcrossChunks(t *testing.T) {
	count := 0
	observer, err := NewIdentityObserver(printfixture.TaskID, tasksession.SessionExpectation{}, func(identity tasksession.SessionIdentity) error {
		count++
		if identity.Provider != config.ProviderAntigravityPrint || identity.ConversationID != agyfixture.Conversation {
			t.Fatalf("identity=%+v", identity)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"status":"SUCCESS","conversation_\u0069d":"\u0031` + agyfixture.Conversation[1:] + `","response":"answer"}`)
	for _, b := range data {
		observer.Observe([]byte{b})
	}
	if completeErr := observer.Complete(); completeErr != nil {
		t.Fatal(completeErr)
	}
	if count != 1 {
		t.Fatalf("callback count=%d want=1", count)
	}
}

func TestIdentityObserverDecodesMixedEscapedAndRawStringsAcrossChunks(t *testing.T) {
	cases := []struct {
		name string
		data string
	}{
		{
			name: "raw key escaped first ID rune",
			data: `{"conversation_id":"\u0031` + agyfixture.Conversation[1:] + `"}`,
		},
		{
			name: "escaped key raw ID",
			data: `{"conversation_\u0069d":"` + agyfixture.Conversation + `"}`,
		},
		{
			name: "mixed key and ID escapes",
			data: `{"conversatio\u006e_id":"123e4567-e89b-12d3-a456-42661417\u0034` + `000"}`,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			count := 0
			observer, err := NewIdentityObserver(printfixture.TaskID, tasksession.SessionExpectation{}, func(identity tasksession.SessionIdentity) error {
				count++
				if identity.ConversationID != agyfixture.Conversation {
					t.Fatalf("identity=%+v", identity)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			for index := 0; index < len(testCase.data); index++ {
				observer.Observe([]byte{testCase.data[index]})
			}
			if completeErr := observer.Complete(); completeErr != nil {
				t.Fatal(completeErr)
			}
			if count != 1 {
				t.Fatalf("callback count=%d want=1", count)
			}
		})
	}
}

func TestIdentityObserverRejectsNonMatchingEscapedStrings(t *testing.T) {
	cases := []string{
		`{"conversation_\u0078d":"` + agyfixture.Conversation + `"}`,
		`{"conversation_\u0069d":"\u007a` + agyfixture.Conversation[1:] + `"}`,
		`{"conversation_id":"123e4567-e89b-12d3-a456-426614174\u007a00"}`,
	}
	for _, data := range cases {
		called := 0
		observer, err := NewIdentityObserver(printfixture.TaskID, tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error {
			called++
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		for index := 0; index < len(data); index++ {
			observer.Observe([]byte{data[index]})
		}
		if completeErr := observer.Complete(); completeErr != nil {
			t.Fatal(completeErr)
		}
		if called != 0 {
			t.Fatalf("nonmatching escaped string produced %d callbacks for %q", called, data)
		}
	}
}

func TestIdentityObserverCompletesOnceAndFreezesLateBytes(t *testing.T) {
	count := 0
	observer, err := NewIdentityObserver(printfixture.TaskID, tasksession.SessionExpectation{}, func(identity tasksession.SessionIdentity) error {
		count++
		if identity.ConversationID != agyfixture.Conversation {
			t.Fatalf("identity=%+v", identity)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(`{"conversation_id":"` + agyfixture.Conversation + `"}`))
	if completeErr := observer.Complete(); completeErr != nil {
		t.Fatal(completeErr)
	}
	observer.Observe([]byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174001"}`))
	if err := observer.Complete(); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("callback count=%d want=1", count)
	}
}

func TestIdentityObserverDoesNotReportPartialEnvelope(t *testing.T) {
	called := false
	observer, err := NewIdentityObserver(printfixture.TaskID, tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error {
		called = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(`{"conversation_id":"` + agyfixture.Conversation[:12]))
	if completeErr := observer.Complete(); completeErr != nil {
		t.Fatal(completeErr)
	}
	observer.Observe([]byte(agyfixture.Conversation[12:] + `"}`))
	if called {
		t.Fatal("partial envelope produced an identity")
	}
}

func TestIdentityObserverRejectsMalformedStringEscapesWithoutGuessing(t *testing.T) {
	for _, data := range [][]byte{
		[]byte(`{"conversation_\u0069d":"\ud83d"}`),
		[]byte(`{"conversation_id":"123e4567-e89b-12d3-a456-42661417400\uD"}`),
		[]byte(`{"conversation_id":"123e4567-e89b-12d3-a456-426614174000\q"}`),
		[]byte(`{"conversation_id":"bad","other":1,"conversation_id":"123e4567-e89b-12d3-a456-426614174000"}`),
		[]byte(`{"response":"{\\"conversation_id\\":\\"123e4567-e89b-12d3-a456-426614174000\\"}"}`),
	} {
		called := false
		observer, err := NewIdentityObserver(printfixture.TaskID, tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error {
			called = true
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		observer.Observe(data)
		if err := observer.Complete(); err != nil {
			t.Fatal(err)
		}
		if called {
			t.Fatalf("malformed or nested string produced identity for %q", data)
		}
	}
}

func TestIdentityObserverHonorsExpectedIDAndCallbackError(t *testing.T) {
	wrong := "123e4567-e89b-12d3-a456-426614174001"
	called := false
	observer, err := NewIdentityObserver(printfixture.TaskID, tasksession.SessionExpectation{Required: true, ID: wrong}, func(tasksession.SessionIdentity) error {
		called = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(`{"conversation_id":"` + agyfixture.Conversation + `"}`))
	if completeErr := observer.Complete(); completeErr != nil {
		t.Fatal(completeErr)
	}
	if called {
		t.Fatal("unexpected conversation ID was recorded")
	}

	callbackErr := errors.New("record failed")
	observer, err = NewIdentityObserver(printfixture.TaskID, tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error { return callbackErr })
	if err != nil {
		t.Fatal(err)
	}
	observer.Observe([]byte(`{"conversation_id":"` + agyfixture.Conversation + `"}`))
	if err := observer.Complete(); !errors.Is(err, callbackErr) {
		t.Fatalf("complete error=%v want=%v", err, callbackErr)
	}
	if err := observer.Complete(); !errors.Is(err, callbackErr) {
		t.Fatalf("repeated complete error=%v want=%v", err, callbackErr)
	}
}

func TestIdentityObserverRejectsInvalidConstruction(t *testing.T) {
	if _, err := NewIdentityObserver("bad", tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error { return nil }); err == nil {
		t.Fatal("invalid task ID was accepted")
	}
	if _, err := NewIdentityObserver(printfixture.TaskID, tasksession.SessionExpectation{Required: true, ID: "bad"}, func(tasksession.SessionIdentity) error { return nil }); err == nil {
		t.Fatal("invalid expected conversation ID was accepted")
	}
	if _, err := NewIdentityObserver(printfixture.TaskID, tasksession.SessionExpectation{ID: "unexpected"}, func(tasksession.SessionIdentity) error { return nil }); err == nil {
		t.Fatal("unexpected fresh continuation ID was accepted")
	}
	if _, err := NewIdentityObserver(printfixture.TaskID, tasksession.SessionExpectation{}, nil); err == nil {
		t.Fatal("nil identity recorder was accepted")
	}
}

func TestIdentityObserverSkipsLargeUnknownKeysAndPayloads(t *testing.T) {
	count := 0
	observer, err := NewIdentityObserver(printfixture.TaskID, tasksession.SessionExpectation{}, func(identity tasksession.SessionIdentity) error {
		count++
		if identity.ConversationID != agyfixture.Conversation {
			t.Fatalf("identity=%+v", identity)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	data := `{"` + strings.Repeat("x", 1<<20) + `":{"id":1,"id":2,"body":"` + strings.Repeat("y", 1<<20) + `"},"conversation_id":"` + agyfixture.Conversation + `","response":"answer","status":"SUCCESS"}`
	for start := 0; start < len(data); start += 32 << 10 {
		observer.Observe([]byte(data[start:min(start+32<<10, len(data))]))
	}
	if err = observer.Complete(); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("large opaque field hid identity: callback count=%d", count)
	}
}
