package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/eventstore"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

type inspectionStopCase struct {
	name         string
	mode         string
	state        protocol.State
	action       string
	acknowledged *bool
}

func TestStopInspectionRoutesOneTargetAndPreservesUncertainty(t *testing.T) {
	cases := []inspectionStopCase{
		{name: "queued remove", mode: "ok", state: protocol.StateQueued, action: "remove", acknowledged: boolPointer(true)},
		{name: "running kill", mode: "ok", state: protocol.StateRunning, action: "kill", acknowledged: boolPointer(true)},
		{name: "refused remove", mode: "stop-refuse", state: protocol.StateQueued, action: "remove", acknowledged: boolPointer(false)},
		{name: "ended no-op", mode: "ok", state: protocol.StateEnded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runInspectionStopCase(t, tc) })
	}
}

func TestStopQueuedInspectionRetiresTerminalTicketBeforeNumericIDReuse(t *testing.T) {
	fake, store := newPrivateInspectionSupervisor(t, "ok")
	id := int64(9)
	identity := protocol.InspectionIdentity{RootID: store.RootID, TaskID: strings.Repeat("b", 32), NumericTaskID: &id}
	writeInspectionStatus(t, fake, identity, id, protocol.StateQueued)
	if err := fake.client.RegisterPrivateTerminalEvent(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	ticketPath := filepath.Join(store.Root, privatepath.SupervisorDirectory, eventstore.TicketDir, "9.json")
	if _, err := os.Lstat(ticketPath); err != nil {
		t.Fatal(err)
	}
	permit := &inspectionTestPermit{
		stopRoot:       identity.RootID,
		stopTask:       identity.TaskID,
		stopTarget:     &id,
		stopSupervisor: fake.client.Binding(),
	}
	result, err := fake.client.StopInspection(t.Context(), permit, identity)
	if err != nil || result.Action != "remove" || result.Acknowledged == nil || !*result.Acknowledged {
		t.Fatalf("queued inspection stop result=%+v err=%v", result, err)
	}
	if _, err = os.Lstat(ticketPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("queued inspection stop retained reusable callback ticket: %v", err)
	}
}

func TestStopInspectionRejectsPermitBindingsBeforeObservation(t *testing.T) {
	baseTarget := int64(7)
	identity := protocol.InspectionIdentity{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32), NumericTaskID: &baseTarget}
	for _, testCase := range []struct {
		name   string
		mutate func(*inspectionTestPermit, *protocol.InspectionIdentity, supervisorref.SupervisorRef)
		want   error
	}{
		{
			name: "wrong root",
			mutate: func(permit *inspectionTestPermit, _ *protocol.InspectionIdentity, _ supervisorref.SupervisorRef) {
				permit.stopRoot = strings.Repeat("c", 32)
			},
			want: taskfault.ErrIdentityMismatch,
		},
		{
			name: "wrong task",
			mutate: func(permit *inspectionTestPermit, _ *protocol.InspectionIdentity, _ supervisorref.SupervisorRef) {
				permit.stopTask = strings.Repeat("c", 32)
			},
			want: taskfault.ErrIdentityMismatch,
		},
		{
			name: "wrong target",
			mutate: func(permit *inspectionTestPermit, _ *protocol.InspectionIdentity, _ supervisorref.SupervisorRef) {
				wrong := int64(8)
				permit.stopTarget = &wrong
			},
			want: taskfault.ErrIdentityMismatch,
		},
		{
			name: "wrong supervisor",
			mutate: func(permit *inspectionTestPermit, _ *protocol.InspectionIdentity, binding supervisorref.SupervisorRef) {
				binding.ConfigDigest = taskdigest.ComputeSHA256([]byte("wrong-config"))
				permit.stopSupervisor = binding
			},
			want: protocol.ErrBinding,
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fake := newInspectionSupervisor(t, "ok")
			candidate := identity
			permitTarget := baseTarget
			permit := &inspectionTestPermit{
				stopRoot:       identity.RootID,
				stopTask:       identity.TaskID,
				stopTarget:     &permitTarget,
				stopSupervisor: fake.client.Binding(),
			}
			testCase.mutate(permit, &candidate, fake.client.Binding())
			result, err := fake.client.StopInspection(context.Background(), permit, candidate)
			if !errors.Is(err, testCase.want) {
				t.Fatalf("unsafe stop permit was accepted: result=%+v err=%v", result, err)
			}
			if permit.calls != 0 || inspectionMutationCount(t, fake) != 0 {
				t.Fatalf("stop permit mismatch consumed or observed supervisor: calls=%d invocations=%+v", permit.calls, commandlog.Read(t, fake.logPath))
			}
		})
	}
}

func inspectionMutationCount(t *testing.T, fake *fakeSupervisor) int {
	t.Helper()
	invocations := commandlog.Read(t, fake.logPath)
	return commandlog.Count(invocations, "status") + commandlog.Count(invocations, "group") + commandlog.Count(invocations, "add") + commandlog.Count(invocations, "remove") + commandlog.Count(invocations, "kill")
}

func runInspectionStopCase(t *testing.T, tc inspectionStopCase) {
	t.Helper()
	fake, identity, id := prepareInspectionStop(t, tc)
	permit := &inspectionTestPermit{
		stopRoot:       identity.RootID,
		stopTask:       identity.TaskID,
		stopTarget:     &id,
		stopSupervisor: fake.client.Binding(),
	}
	result, err := fake.client.StopInspection(context.Background(), permit, identity)
	assertInspectionStopResult(t, tc, result, err, permit, id)
	assertInspectionStopCommand(t, fake, tc, id)
}

func prepareInspectionStop(t *testing.T, tc inspectionStopCase) (*fakeSupervisor, protocol.InspectionIdentity, int64) {
	t.Helper()
	fake := newInspectionSupervisor(t, tc.mode)
	fixture := newTaskFixture(t, fake.client.Binding())
	prepared, err := fixture.taskDir.PrepareSubmission(fake.client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	record, err := prepared.Record()
	if err != nil {
		t.Fatal(err)
	}
	if releaseErr := prepared.Release(); releaseErr != nil {
		t.Fatal(releaseErr)
	}
	id := int64(7)
	identity := protocol.InspectionIdentity{RootID: record.RootID, TaskID: record.TaskID, NumericTaskID: &id}
	writeInspectionStatus(t, fake, identity, id, tc.state)
	return fake, identity, id
}

func assertInspectionStopResult(t *testing.T, tc inspectionStopCase, result StopResult, err error, permit *inspectionTestPermit, id int64) {
	t.Helper()
	assertInspectionStopError(t, tc, result, err)
	assertInspectionStopFields(t, tc, result, permit, id)
	assertInspectionStopAcknowledgment(t, tc, result)
}

func assertInspectionStopError(t *testing.T, tc inspectionStopCase, result StopResult, err error) {
	t.Helper()
	if tc.mode == "stop-refuse" {
		if err == nil || result.Acknowledged == nil || *result.Acknowledged {
			t.Fatalf("refusal did not remain uncertain: result=%+v err=%v", result, err)
		}
	} else if err != nil {
		t.Fatal(err)
	}
}

func assertInspectionStopFields(t *testing.T, tc inspectionStopCase, result StopResult, permit *inspectionTestPermit, id int64) {
	t.Helper()
	if !result.Requested || !result.Matched || result.ObservedState != tc.state || result.NumericTaskID == nil || *result.NumericTaskID != id {
		t.Fatalf("wrong inspection stop observation: %+v", result)
	}
	if result.Action != tc.action || result.Attempted != (tc.action != "") || permit.calls != boolToInt(tc.action != "") {
		t.Fatalf("wrong inspection stop routing: result=%+v permit_calls=%d", result, permit.calls)
	}
}

func assertInspectionStopAcknowledgment(t *testing.T, tc inspectionStopCase, result StopResult) {
	t.Helper()
	if tc.acknowledged == nil {
		if result.Acknowledged != nil {
			t.Fatalf("ended inspection acquired acknowledgment: %+v", result)
		}
	} else if result.Acknowledged == nil || *result.Acknowledged != *tc.acknowledged {
		t.Fatalf("wrong inspection acknowledgment: %+v", result)
	}
}

func assertInspectionStopCommand(t *testing.T, fake *fakeSupervisor, tc inspectionStopCase, id int64) {
	t.Helper()
	invocations := commandlog.Read(t, fake.logPath)
	if tc.action == "" {
		if commandlog.Count(invocations, "remove") != 0 || commandlog.Count(invocations, "kill") != 0 {
			t.Fatalf("ended inspection mutated supervisor: %+v", invocations)
		}
		return
	}
	want := []string{"-c", fake.configPath, tc.action, strconv.FormatInt(id, 10)}
	var mutation []string
	for _, invocation := range invocations {
		if len(invocation) > 2 && invocation[2] == tc.action {
			mutation = invocation
		}
	}
	if !slices.Equal(mutation, want) {
		t.Fatalf("wrong inspection stop argv: got=%q want=%q", mutation, want)
	}
}

func TestStopInspectionWithoutSavedTargetNeverReconcilesOrMutates(t *testing.T) {
	fake := newInspectionSupervisor(t, "ok")
	identity := protocol.InspectionIdentity{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32)}
	permit := &inspectionTestPermit{}
	result, err := fake.client.StopInspection(context.Background(), permit, identity)
	if !errors.Is(err, protocol.ErrUnknown) || !result.Requested || result.Attempted || result.Matched || result.NumericTaskID != nil || permit.calls != 0 {
		t.Fatalf("missing target was routed: result=%+v err=%v permit_calls=%d", result, err, permit.calls)
	}
	if commandlog.Count(commandlog.Read(t, fake.logPath), "status") != 0 {
		t.Fatalf("missing target triggered status reconciliation: %+v", commandlog.Read(t, fake.logPath))
	}
}
