package alertrecord

import (
	"strings"
	"testing"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

var root, id = strings.Repeat("a", 32), strings.Repeat("b", 32)

func attempt() Attempt {
	return Attempt{SchemaVersion: 1, RootID: root, TaskID: id, Question: Question{Ordinal: 3, RequestID: strings.Repeat("c", 32), Number: 2}, Channel: Command, At: "2026-01-02T03:04:05Z"}
}

func TestQuestionsAreCountedOverTheWholeTask(t *testing.T) {
	request := taskinteraction.InteractionRequest{ID: "r", Questions: make([]taskinteraction.InteractionQuestion, 2)}
	got := Questions(request, 4)
	if len(got) != 2 || got[0] != (Question{Ordinal: 5, RequestID: "r", Number: 1}) || got[1] != (Question{Ordinal: 6, RequestID: "r", Number: 2}) {
		t.Fatalf("questions = %+v", got)
	}
}

func TestClaimAndResultNeverShareAFile(t *testing.T) {
	claim, result := attempt(), attempt()
	result.State = Failed
	if claim.Name() != "000003-command-claim.json" || result.Name() != "000003-command-result.json" {
		t.Fatalf("names %q and %q", claim.Name(), result.Name())
	}
}

func TestAttemptValidation(t *testing.T) {
	if err := attempt().Validate(root, id); err != nil {
		t.Fatal(err)
	}
	for name, damage := range map[string]func(*Attempt){
		"another task":          func(a *Attempt) { a.TaskID = root },
		"another root":          func(a *Attempt) { a.RootID = id },
		"newer version":         func(a *Attempt) { a.SchemaVersion = 2 },
		"no ordinal":            func(a *Attempt) { a.Question.Ordinal = 0 },
		"number beyond ordinal": func(a *Attempt) { a.Question.Number = 4 },
		"request text":          func(a *Attempt) { a.Question.RequestID = "Which color?" },
		"channel":               func(a *Attempt) { a.Channel = "email" },
		"state":                 func(a *Attempt) { a.State = "seen" },
		"time":                  func(a *Attempt) { a.At = "now" },
	} {
		damaged := attempt()
		damage(&damaged)
		if damaged.Validate(root, id) == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestSessionWithoutAReadableSettingUsesNoChannel(t *testing.T) {
	session := Session{SchemaVersion: 1, RootID: root, TaskID: id, SettingUnreadable: true}
	if err := session.Validate(root, id); err != nil {
		t.Fatal(err)
	}
	if session.Desktop = true; session.Validate(root, id) == nil {
		t.Fatal("a guessed channel was accepted")
	}
}
