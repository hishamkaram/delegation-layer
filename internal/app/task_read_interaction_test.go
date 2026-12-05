package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func interactiveConnectorFixture(t *testing.T) *connectorFixture {
	t.Helper()
	f := newConnectorFixture(t)
	request, meta, err := f.task.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request.TaskID = strings.Repeat("f", 32)
	request.RequestedConfig.Interactive = true
	meta.TaskID, meta.RequestedConfig = request.TaskID, request.RequestedConfig
	td, err := f.store.CreateTask(request.TaskID, request, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := permit.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	for _, operation := range []func() error{permit.Consume, func() error { return td.RecordStarted(0) }, td.BeginInteraction, func() error {
		return td.RecordInteraction(task.InteractionEvent{Kind: "ready", TurnID: "turn", Capabilities: &task.InteractionCapabilities{Clarification: true, Steering: true}})
	}, func() error {
		return td.RecordInteraction(task.InteractionEvent{Kind: "request", Request: &task.InteractionRequest{ID: "question", TurnID: "turn", Blocking: true, Questions: []task.InteractionQuestion{{ID: "color", Text: "Choose", Options: []string{"Blue", "Red"}}}}})
	}} {
		if err = operation(); err != nil {
			t.Fatal(err)
		}
	}
	f.task, f.request = td, request
	return f
}

func TestGuardedInteractionReplySteerEventsAndExactLogsUseCanonicalTask(t *testing.T) {
	f := interactiveConnectorFixture(t)
	answers := filepath.Join(t.TempDir(), "answers.json")
	writeAppTestFile(t, answers, []byte(`{"color":["Blue"]}`))
	first, code := f.public(t, "reply", f.request.TaskID, "--request", "question", "--answers", answers, "--id", strings.Repeat("a", 32))
	assertGuardedDelivery(t, first, code, strings.Repeat("a", 32))
	replay, code := f.public(t, "reply", f.request.TaskID, "--request", "question", "--answers", answers, "--id", strings.Repeat("a", 32))
	assertGuardedDelivery(t, replay, code, strings.Repeat("a", 32))
	brief := filepath.Join(t.TempDir(), "guidance.txt")
	writeAppTestFile(t, brief, []byte("continue with the existing task"))
	steered, code := f.public(t, "steer", f.request.TaskID, "--brief", brief, "--id", strings.Repeat("b", 32))
	assertGuardedDelivery(t, steered, code, strings.Repeat("b", 32))
	if err := f.task.WriteRawFiles(string([]byte{'a', 0xff, 0, 'z'}), ""); err != nil {
		t.Fatal(err)
	}
	before := snapshotRebootTaskFiles(t, f.task.Dir)
	events, code := f.public(t, "events", f.request.TaskID, "--after", "0")
	if code != 0 || events.TaskRead == nil || events.TaskRead.Events == nil || events.Cursor == nil || len(*events.TaskRead.Events) < 4 {
		t.Fatalf("guarded events lost bounded journal: %+v exit=%d", events, code)
	}
	logs, code := f.public(t, "logs", f.request.TaskID, "--stream", "stdout", "--offset", "1", "--limit", "2")
	if code != 0 || logs.TaskRead == nil || logs.TaskRead.LogRange == nil || !bytes.Equal(logs.TaskRead.LogRange.Data, []byte{0xff, 0}) {
		t.Fatalf("guarded log bytes changed: %+v exit=%d", logs, code)
	}
	if after := snapshotRebootTaskFiles(t, f.task.Dir); !reflect.DeepEqual(before, after) {
		t.Fatal("guarded reads changed canonical task records")
	}
	if _, err := f.task.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("interaction journey enqueued task: %v", err)
	}
}

func assertGuardedDelivery(t *testing.T, response Response, code int, id string) {
	t.Helper()
	if code != 0 || response.Delivery == nil || response.Delivery.MessageID != id || response.Delivery.State != "queued" {
		t.Fatalf("guarded inbox did not preserve idempotent delivery: %+v exit=%d", response, code)
	}
}

func TestGuardedInteractionConflictReturnsTypedSafeFailure(t *testing.T) {
	f := interactiveConnectorFixture(t)
	answers := filepath.Join(t.TempDir(), "private-answers.json")
	writeAppTestFile(t, answers, []byte(`{"color":["Blue"]}`))
	id := strings.Repeat("a", 32)
	first, code := f.public(t, "reply", f.request.TaskID, "--request", "question", "--answers", answers, "--id", id)
	assertGuardedDelivery(t, first, code, id)
	writeAppTestFile(t, answers, []byte(`{"color":["Red"]}`))
	refused, code := f.public(t, "reply", f.request.TaskID, "--request", "question", "--answers", answers, "--id", id)
	if code == 0 || refused.Failure == nil || refused.Failure.Code != "interaction_conflict" || refused.Delivery != nil {
		t.Fatalf("changed reply did not return typed conflict: %+v exit=%d", refused, code)
	}
	if strings.Contains(refused.Error, answers) || strings.Contains(refused.Error, "Red") {
		t.Fatalf("guarded error exposed private input: %q", refused.Error)
	}
}

func TestGuardedInteractionOriginReadFaultReturnsSafeTypedFailure(t *testing.T) {
	f := newConnectorFixture(t)
	privatePath := filepath.Join(t.TempDir(), "private-origin.json")
	var stdout, stderr bytes.Buffer
	code := Run([]string{"steer", f.request.TaskID, "--id", strings.Repeat("a", 32), "--brief", privatePath, "--root", f.store.Root, "--expected-root", f.rootToken, "--expected-project", f.projectToken, "--expected-origin", privatePath, "--json"}, &stdout, &stderr, f.deps)
	var response Response
	if err := decodePublicReadResponse(stdout.Bytes(), &response); err != nil {
		t.Fatalf("structured failure missing: exit=%d stdout=%s stderr=%s: %v", code, stdout.Bytes(), stderr.Bytes(), err)
	}
	if code == 0 || response.Failure == nil || response.Failure.Code != "observation_failed" || strings.Contains(response.Error, privatePath) {
		t.Fatalf("origin read fault leaked input or lost typed category: %+v", response)
	}
}
