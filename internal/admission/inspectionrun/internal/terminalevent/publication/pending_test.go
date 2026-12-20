package publication_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun/internal/terminalevent/testsupport/commandtrace"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun/internal/terminalevent/testsupport/maintenancebatch"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun/internal/terminalevent/testsupport/maintenanceproof"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun/internal/terminalevent/testsupport/terminalstatus"
	admissionterminal "github.com/hishamkaram/delegation-layer/internal/admission/terminal"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	admissionsupervisorfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/supervisorfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	inspectionmaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/queuemaintenance/inspection"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type pendingPublicationFixture struct {
	store        *taskdir.Store
	client       *pueue.Client
	observations []queueobservation.InspectionObservation
	commands     *commandtrace.Recorder
	launches     *atomic.Int32
	block        string
	release      string
}

func newPendingPublicationFixture(t *testing.T) pendingPublicationFixture {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	gate := t.TempDir()
	fixture := pendingPublicationFixture{
		store: store, commands: &commandtrace.Recorder{}, launches: &atomic.Int32{},
		block: filepath.Join(gate, "block"), release: filepath.Join(gate, "release"),
	}
	fixture.client, _, _ = admissionsupervisorfixture.NewTerminalEventInspectionSupervisorWithObserver(
		t, store, admissionterminal.TerminalEvidence{}, func(context.Context, string, string, []string) error {
			fixture.launches.Add(1)
			return nil
		}, fixture.commands.Observe,
		"FAKE_BLOCK_CLEANUP_STATUS="+fixture.block, "FAKE_RELEASE_CLEANUP_STATUS="+fixture.release,
	)
	t.Cleanup(func() { releasePublicationCommand(t, fixture.release) })
	jobs := make([]queuestatus.Job, 0, 2)
	operations := make([]*inspectionop.Operation, 0, 2)
	for index := range 2 {
		operation, job := admissioncleanupfixture.NewTerminalInspectionCleanupOperationForTask(t, store, fixture.client, inspectioncontract.ResultEligible, true, fmt.Sprintf("%032x", index+1), int64(index+7))
		admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
		if err := operation.RecordReceiptContext(t.Context(), job.ID); err != nil {
			t.Fatal(err)
		}
		if err := fixture.client.RegisterPrivateTerminalEvent(t.Context(), job.ID); err != nil {
			t.Fatal(err)
		}
		jobs, operations = append(jobs, job), append(operations, operation)
	}
	terminalstatus.Write(t, store, jobs)
	for _, operation := range operations {
		identity, err := inspectionqueue.InspectionIdentityContext(t.Context(), operation)
		if err != nil {
			t.Fatal(err)
		}
		observation, err := fixture.client.ReconcileInspection(t.Context(), identity)
		if err != nil || !observation.Matched {
			t.Fatalf("initial exact inspection observation: %+v, %v", observation, err)
		}
		fixture.observations = append(fixture.observations, observation)
	}
	return fixture
}

func TestTerminalObservationPendingCannotLoseInspectionCleanupCandidate(t *testing.T) {
	fixture := newPendingPublicationFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), inspectioncontract.AdmissionTimeout)
	defer cancel()
	if !inspectionmaintenance.RequestInspectionQueueMaintenance(ctx, fixture.client, fixture.observations[0]) {
		t.Fatal("first observation did not hand off maintenance")
	}
	if err := os.WriteFile(fixture.block, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !inspectionmaintenance.RequestInspectionQueueMaintenance(ctx, fixture.client, fixture.observations[1]) {
		t.Fatal("pending publication did not hand off full recovery")
	}
	started := requireBlockedPublication(t, ctx, fixture)
	releasePublicationCommand(t, fixture.release)
	maintenancebatch.Run(t, ctx, fixture.client, fixture.launches.Load(), 2)
	if err := fixture.client.Close(); err != nil {
		t.Fatal(err)
	}
	requirePublicationCommandCompleted(t, fixture.commands.Snapshot(), started)
	removals := filepath.Join(fixture.store.Root, ".supervisor", "terminal-event-removals")
	data, err := os.ReadFile(removals)
	if err != nil {
		t.Fatal(err)
	}
	ids := strings.Fields(string(data))
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"7", "8"}) {
		t.Errorf("settled publication recovery removed %v, want [7 8]", ids)
	}
	maintenanceproof.RequireSettled(t, fixture.store.Root)
	for _, directory := range []string{"terminal-event-tickets", "terminal-events"} {
		for _, id := range []int64{7, 8} {
			path := filepath.Join(fixture.store.Root, ".supervisor", directory, strconv.FormatInt(id, 10)+".json")
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Errorf("full recovery did not retire %s record %d: %v", directory, id, err)
			}
		}
	}
}

func releasePublicationCommand(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Error(err)
	}
}

func requireBlockedPublication(t *testing.T, ctx context.Context, fixture pendingPublicationFixture) queueprotocol.CommandEvent {
	t.Helper()
	admissionruntimefixture.WaitForTestPath(t, filepath.Join(fixture.store.Root, ".supervisor", "terminal-event-status-blocked"))
	for index, want := range []bool{true, false} {
		_, found, err := fixture.client.ReadPrivateTerminalEvent(ctx, int64(index+7))
		if err != nil || found != want {
			t.Fatalf("pre-recovery event %d: found=%t want=%t err=%v", index+7, found, want, err)
		}
	}
	journal := maintenanceproof.Read(t, fixture.store.Root)
	if journal.FullRequested == 0 || journal.Completed >= journal.FullRequested {
		t.Fatalf("failed publication lost full recovery wake: %+v", journal)
	}
	label := *fixture.observations[1].Job.Label
	for _, event := range slices.Backward(fixture.commands.Snapshot()) {
		if event.Stage == "started" && slices.ContainsFunc(event.Argv, func(arg string) bool { return strings.Contains(arg, label) }) {
			if event.CommandID == "" || event.PID <= 0 {
				t.Fatalf("blocked publication has no owned started command identity: %+v", event)
			}
			if _, completed := publicationCompletion(fixture.commands.Snapshot(), event.CommandID); completed {
				t.Fatal("publication command completed before its release gate")
			}
			return event
		}
	}
	t.Fatal("blocked publication did not expose its actual started command")
	return queueprotocol.CommandEvent{}
}

func requirePublicationCommandCompleted(t *testing.T, events []queueprotocol.CommandEvent, started queueprotocol.CommandEvent) {
	t.Helper()
	if event, found := publicationCompletion(events, started.CommandID); !found || event.ExitCode != 0 {
		t.Fatalf("blocked command did not settle naturally: id=%s pid=%d events=%+v", started.CommandID, started.PID, events)
	}
}

func publicationCompletion(events []queueprotocol.CommandEvent, id string) (queueprotocol.CommandEvent, bool) {
	for _, event := range events {
		if event.CommandID == id && event.Stage == "completed" {
			return event, true
		}
	}
	return queueprotocol.CommandEvent{}, false
}
