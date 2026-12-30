package notice

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task/alertrecord"
)

var (
	taskID    = strings.Repeat("a", 32)
	requestID = strings.Repeat("b", 32)
	deadline  = time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	question  = alertrecord.Question{Ordinal: 3, RequestID: requestID, Number: 2}
)

func TestAlertCarriesOnlyIdentityProviderAndDeadline(t *testing.T) {
	message, err := New(taskID, "claude:print", question, deadline)
	if err != nil {
		t.Fatal(err)
	}
	input, err := message.JSON()
	if err != nil {
		t.Fatal(err)
	}
	want := `{"schema_version":1,"kind":"question_waiting","message":"A Delegate task is waiting for you","task_id":"` + taskID + `","request_id":"` + requestID + `","question":2,"provider":"claude:print","deadline":"2026-01-02T03:04:05Z"}`
	if string(input) != want {
		t.Errorf("command input\n%s\nwant\n%s", input, want)
	}
	body := "claude:print asked a question. Answer before 2026-01-02 04:04 CET.\nTask " + taskID + "\nQuestion 2 of request " + requestID
	if got := message.Body(time.FixedZone("CET", 3600)); got != body {
		t.Errorf("desktop text\n%s\nwant\n%s", got, body)
	}
}

func TestUnlimitedTaskNamesNoDeadline(t *testing.T) {
	message, err := New(taskID, "codex:exec", question, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	input, err := message.JSON()
	if err != nil || strings.Contains(string(input), "deadline") || !strings.Contains(message.Body(time.UTC), "No time limit.") {
		t.Fatalf("input %s, body %q, error %v", input, message.Body(time.UTC), err)
	}
}

// An identity that a provider could write may carry the question itself.
func TestProviderTextIsRefused(t *testing.T) {
	for name, build := range map[string]func() (Notice, error){
		"task": func() (Notice, error) { return New("Which color?", "codex:exec", question, deadline) },
		"request": func() (Notice, error) {
			return New(taskID, "codex:exec", alertrecord.Question{Ordinal: 1, RequestID: "Which color?", Number: 1}, deadline)
		},
		"provider": func() (Notice, error) { return New(taskID, "Which color?", question, deadline) },
	} {
		if _, err := build(); err == nil {
			t.Errorf("%s text accepted", name)
		}
	}
}
