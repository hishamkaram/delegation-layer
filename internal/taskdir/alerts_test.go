package taskdir_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task/alertrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

const alertDesktop, alertCommand = alertrecord.Desktop, alertrecord.Command

func ask(t *testing.T, td *taskdir.TaskDir, id string, questions ...string) taskinteraction.InteractionRequest {
	t.Helper()
	request := taskinteraction.InteractionRequest{ID: strings.Repeat(id, 32), TurnID: "turn-1"}
	for _, text := range questions {
		request.Questions = append(request.Questions, taskinteraction.InteractionQuestion{ID: text, Text: text, FreeText: true})
	}
	testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &request}))
	return request
}

func readAlerts(t *testing.T, store *taskdir.Store, id string) (*alertrecord.History, error) {
	t.Helper()
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	defer func() { testassert.Must(t, reader.Close()) }()
	return reader.ReadTaskAlerts(t.Context(), id)
}

func TestTaskFolderKeepsEachAlertOnce(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	ctx, now := t.Context(), time.Now()
	if history, err := readAlerts(t, store, td.TaskID); err != nil || !reflect.DeepEqual(history, &alertrecord.History{}) {
		t.Fatalf("before any question: %+v, %v", history, err)
	}
	testassert.Must(t, td.BeginAlerts(ctx, alertrecord.Session{Desktop: true}))
	if err := td.BeginAlerts(ctx, alertrecord.Session{Command: true}); !errors.Is(err, alertrecord.ErrClaimed) {
		t.Fatalf("a second runner changed the session: %v", err)
	}
	question := alertrecord.Questions(ask(t, td, "a", "one"), 0)[0]
	testassert.Must(t, td.ClaimAlert(ctx, question, alertDesktop, now))
	if err := td.ClaimAlert(ctx, question, alertDesktop, now); !errors.Is(err, alertrecord.ErrClaimed) {
		t.Fatalf("an alert was claimed twice: %v", err)
	}
	history, err := readAlerts(t, store, td.TaskID)
	testassert.Must(t, err)
	if history.Session == nil || !history.Session.Uses(alertDesktop) || history.Session.Uses(alertCommand) {
		t.Fatalf("session = %+v", history.Session)
	}
}

func TestReportTellsEachAlertAndQuestionApart(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	ctx, now := t.Context(), time.Now()
	testassert.Must(t, td.BeginAlerts(ctx, alertrecord.Session{Desktop: true, Command: true}))
	first := alertrecord.Questions(ask(t, td, "a", "one", "two"), 0)
	second := alertrecord.Questions(ask(t, td, "b", "three"), 2)
	testassert.Must(t, td.ClaimAlert(ctx, first[0], alertDesktop, now))
	testassert.Must(t, td.FinishAlert(ctx, first[0], alertDesktop, alertrecord.Accepted, now))
	testassert.Must(t, td.ClaimAlert(ctx, second[0], alertCommand, now))
	testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "resolved", RequestID: first[0].RequestID}))

	history, err := readAlerts(t, store, td.TaskID)
	testassert.Must(t, err)
	type claims = map[alertrecord.Channel]bool
	type results = map[alertrecord.Channel]alertrecord.State
	want := []alertrecord.Saved{
		{Question: first[0], Claimed: claims{alertDesktop: true}, Results: results{alertDesktop: alertrecord.Accepted}},
		{Question: first[1], Claimed: claims{}, Results: results{}},
		{Question: second[0], Waiting: true, Claimed: claims{alertCommand: true}, Results: results{}},
	}
	if !reflect.DeepEqual(history.Questions, want) {
		t.Fatalf("questions = %+v\nwant %+v", history.Questions, want)
	}
}

func TestAlertReportIsBoundedToTheNewestQuestions(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		ask(t, td, id, "one", "two", "three", "four")
	}
	history, err := readAlerts(t, store, td.TaskID)
	testassert.Must(t, err)
	if len(history.Questions) != 16 || history.Omitted != 4 || history.Questions[0].Question.Ordinal != 5 {
		t.Fatalf("%d questions, %d omitted", len(history.Questions), history.Omitted)
	}
}

func TestDamagedAlertRecordIsAnErrorNotAGuess(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	testassert.Must(t, td.BeginAlerts(t.Context(), alertrecord.Session{Desktop: true}))
	question := alertrecord.Questions(ask(t, td, "a", "one"), 0)[0]
	testassert.Must(t, td.ClaimAlert(t.Context(), question, alertDesktop, time.Now()))
	testassert.Must(t, td.FinishAlert(t.Context(), question, alertDesktop, alertrecord.Accepted, time.Now()))
	testassert.Must(t, os.Remove(filepath.Join(td.Dir, "alerts", "000001-desktop-claim.json")))
	if history, err := readAlerts(t, store, td.TaskID); err == nil || history != nil {
		t.Fatalf("a result without its claim = %+v, %v", history, err)
	}
}

func TestOnlyTheRunnerOfAnOpenTaskRecordsAlerts(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	other, err := store.OpenTask(td.TaskID)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, other.Close()) }()
	if err = other.BeginAlerts(t.Context(), alertrecord.Session{Desktop: true}); err == nil {
		t.Fatal("a process that does not run the task recorded a session")
	}
	question := alertrecord.Question{Ordinal: 1, RequestID: strings.Repeat("a", 32), Number: 1}
	if err = td.FinishAlert(t.Context(), question, alertDesktop, "", time.Now()); err == nil {
		t.Fatal("a result without a state was recorded")
	}
}
