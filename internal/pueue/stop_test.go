package pueue

import (
	"context"
	"errors"
	"os/exec"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type targetedStopCase struct {
	name      string
	mode      string
	state     protocol.State
	action    string
	ack       *bool
	wantError error
}

func boolPointer(value bool) *bool { return &value }
func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func TestStopWithoutSavedTargetNeverReconcilesOrMutates(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	fixture := newTaskFixture(t, fake.client.Binding())
	record := createSubmission(t, fixture, fake.client.Binding())
	queuefixture.WriteStatus(t, fake.statusPath, record.RootID, record.TaskID, 7, protocol.StateRunning)
	permit := createStopPermit(t, fixture)
	before := len(commandlog.Read(t, fake.logPath))
	result, err := fake.client.Stop(context.Background(), permit)
	if !errors.Is(err, protocol.ErrUnknown) || !result.Requested || result.Attempted || result.Matched || result.NumericTaskID != nil {
		t.Fatalf("missing target was routed: %+v %v", result, err)
	}
	if after := len(commandlog.Read(t, fake.logPath)); after != before {
		t.Fatalf("missing target triggered a fresh status lookup: before=%d after=%d", before, after)
	}
	if err := permit.Release(); err != nil {
		t.Fatal(err)
	}
}

func prepareTargetedStop(t *testing.T, mode string, state protocol.State) (*fakeSupervisor, *taskFixture, *taskdir.StopPermit, *tasksubmit.SubmitRecord) {
	t.Helper()
	fake := newFakeSupervisor(t, mode)
	fixture := newTaskFixture(t, fake.client.Binding())
	record := createSubmission(t, fixture, fake.client.Binding())
	queuefixture.WriteStatus(t, fake.statusPath, record.RootID, record.TaskID, 7, state)
	identity := identityFromRecord(record)
	id := int64(7)
	identity.NumericTaskID = &id
	observation, err := fake.client.Reconcile(context.Background(), identity)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := observation.Receipt()
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.taskDir.RecordSupervisorReceipt(*receipt); err != nil {
		t.Fatal(err)
	}
	permit := createStopPermit(t, fixture)
	return fake, fixture, permit, record
}

func TestTargetedStopRoutesStateAndSeparatesAcknowledgment(t *testing.T) {
	cases := []targetedStopCase{
		{name: "queued acknowledged remove", mode: "ok", state: protocol.StateQueued, action: "remove", ack: boolPointer(true)},
		{name: "running acknowledged kill", mode: "ok", state: protocol.StateRunning, action: "kill", ack: boolPointer(true)},
		{name: "queued refusal", mode: "stop-refuse", state: protocol.StateQueued, action: "remove", ack: boolPointer(false)},
		{name: "queued output uncertainty", mode: "stop-overflow", state: protocol.StateQueued, action: "remove", wantError: protocol.ErrControlLimit},
		{name: "ended no mutation", mode: "ok", state: protocol.StateEnded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runTargetedStopCase(t, tc) })
	}
}

func runTargetedStopCase(t *testing.T, tc targetedStopCase) {
	t.Helper()
	fake, _, permit, _ := prepareTargetedStop(t, tc.mode, tc.state)
	t.Cleanup(func() {
		if err := permit.Release(); err != nil {
			t.Error(err)
		}
	})
	result, err := fake.client.Stop(context.Background(), permit)
	assertTargetedStopError(t, tc, err)
	if result.ObservedState != tc.state || !result.Matched {
		t.Fatalf("wrong stop observation: %+v", result)
	}
	if result.Action != tc.action || result.Attempted != (tc.action != "") {
		t.Fatalf("wrong stop routing: %+v", result)
	}
	assertTargetedStopAcknowledgment(t, tc, result)
	if commandlog.Count(commandlog.Read(t, fake.logPath), tc.action) != boolToInt(tc.action != "") {
		t.Fatalf("mutation count changed: %+v", commandlog.Read(t, fake.logPath))
	}
}

func assertTargetedStopError(t *testing.T, tc targetedStopCase, err error) {
	t.Helper()
	if tc.wantError != nil {
		if !errors.Is(err, tc.wantError) {
			t.Fatalf("unexpected stop error: %v", err)
		}
		return
	}
	if tc.mode == "stop-refuse" {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("refusal did not preserve CLI exit error: %v", err)
		}
		return
	}
	if tc.state != protocol.StateEnded && err != nil {
		t.Fatal(err)
	}
}

func assertTargetedStopAcknowledgment(t *testing.T, tc targetedStopCase, result StopResult) {
	t.Helper()
	if tc.ack == nil {
		if result.Acknowledged != nil {
			t.Fatalf("uncertain stop acquired acknowledgment: %+v", result)
		}
		return
	}
	if result.Acknowledged == nil || *result.Acknowledged != *tc.ack {
		t.Fatalf("wrong acknowledgment: %+v", result)
	}
}
