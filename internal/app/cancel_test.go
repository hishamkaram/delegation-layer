package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalcommand"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicaltask"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/savedqueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/probefixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"

	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// savedPrivateCancelFixture composes a ready saved private pair, a production
// task store, and one admitted queue row. The pair is a shell fixture, not a
// native Pueue daemon; it proves the public command composition only.
type savedPrivateCancelFixture struct {
	component                            *componentfixture.Owner
	root, client, daemon, runner         string
	statusPath, commandLog, daemonStarts string
	readyPath                            string
	options                              pueue.Options
	saved                                supervisorref.SupervisorRef
	store                                *taskdir.Store
	td                                   *taskdir.TaskDir
	taskID                               string
}

func newSavedPrivateCancelFixture(t *testing.T, state queueprotocol.State) *savedPrivateCancelFixture {
	t.Helper()
	owner := componentfixture.New(t, componentfixture.Persistent)
	base := owner.Base()
	fixture := &savedPrivateCancelFixture{
		component:    owner,
		root:         owner.Root(),
		client:       filepath.Join(base, "pair", "pueue"),
		daemon:       filepath.Join(base, "pair", "pueued"),
		runner:       filepath.Join(base, "runner"),
		statusPath:   filepath.Join(base, "status.json"),
		commandLog:   filepath.Join(base, "commands.log"),
		daemonStarts: filepath.Join(base, "daemon-starts.log"),
		readyPath:    filepath.Join(base, "private-ready"),
		options:      historicalpair.Options(),
	}
	workspace := filepath.Join(base, "workspace")
	for _, directory := range []string{filepath.Dir(fixture.client), workspace} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	pidPath := filepath.Join(fixture.root, ".supervisor", "run", "pueue.pid")
	execfixture.WriteExecutable(t, fixture.client, historicalpair.Client("A", fixture.readyPath, pidPath, fixture.statusPath, fixture.commandLog))
	execfixture.WriteExecutable(t, fixture.daemon, historicalpair.Daemon("A", fixture.readyPath, pidPath, fixture.daemonStarts))
	execfixture.WriteExecutable(t, fixture.runner, "#!/bin/sh\nexit 0\n")
	store, err := taskdir.InitStore(fixture.root)
	owner.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	fixture.store = store
	t.Cleanup(func() { fixture.close(t) })
	bound, err := owner.BindPrivate(t.Context(), fixture.client, fixture.daemon, fixture.options)
	if err != nil {
		t.Fatalf("bind saved private pair: %v", err)
	}
	fixture.saved = bound.Binding()
	if fixture.saved.DaemonExecutable != fixture.daemon || fixture.saved.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 || fixture.saved.DaemonSHA256 != "" {
		t.Fatalf("saved private pair lacks daemon provenance: %+v", fixture.saved)
	}
	probefixture.ListenSupervisorProbeTestEndpoint(t, fixture.saved.Endpoint)
	fixture.admitTask(t, workspace, state)
	if err = os.WriteFile(fixture.commandLog, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func (f *savedPrivateCancelFixture) admitTask(t *testing.T, workspace string, state queueprotocol.State) {
	t.Helper()
	canonicalWorkspace, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	brief := []byte("saved private cancel")
	request := historicaltask.Record(f.store.RootID, canonicalWorkspace, brief)
	profile := fixtureturn.ExecutionProfile(&request, f.runner, nil)
	meta := tasktaskmeta.NewMeta(request, profile, f.saved, f.runner, metarecord.RunnerOwnershipCustom, "saved-private-cancel-test")
	if f.td, err = f.store.CreateTask(request.TaskID, &request, brief, &meta); err != nil {
		t.Fatal(err)
	}
	f.taskID = request.TaskID
	permit, err := f.td.PrepareSubmission(f.saved)
	if err != nil {
		t.Fatal(err)
	}
	submission, err := historicaltask.Consume(permit)
	if err != nil {
		t.Fatal(err)
	}
	numericTaskID := int64(7)
	identity := queueprotocol.Identity{RootID: submission.RootID, TaskID: submission.TaskID, SpecSHA256: submission.SpecSHA256, MetaSHA256: submission.MetaSHA256, NumericTaskID: &numericTaskID}
	savedqueue.Write(t, f.statusPath, identity.Label(), state)
	observation := queueobservation.Observation{Matched: true, State: state, Identity: identity, Binding: f.saved, NumericTaskID: numericTaskID}
	receipt, err := observation.Receipt()
	if err != nil {
		t.Fatal(err)
	}
	if err = f.td.RecordSupervisorReceipt(*receipt); err != nil {
		t.Fatal(err)
	}
}

func (f *savedPrivateCancelFixture) close(t *testing.T) {
	t.Helper()
	f.component.OwnTask(f.td)
	f.component.Cleanup(t)
}

func (f *savedPrivateCancelFixture) cancel(t *testing.T) (int, controlresponse.Envelope) {
	t.Helper()
	deps := Dependencies{
		ResourceChecker:             resourcecheck.Clear(),
		PredicateRegistry:           predicate.Default,
		SupervisorOptions:           f.options,
		InitialSupervisorExecutable: f.client,
		RunnerExecutable:            f.runner,
	}
	deps.SupervisorOptions.ControlOwnerExecutable = applaunch.Executable(t)
	var stdout, stderr bytes.Buffer
	code := Run([]string{"cancel", f.taskID, "--root", f.root, "--json"}, &stdout, &stderr, deps)
	return code, historicalcommand.Decode(t, stdout.Bytes(), stderr.Bytes(), code)
}

func (f *savedPrivateCancelFixture) commands(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(f.commandLog)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// snapshot captures the immutable task history and private supervisor state
// that a saved-binding cancel may read but must never rewrite.
func (f *savedPrivateCancelFixture) snapshot(t *testing.T) []map[string][]byte {
	t.Helper()
	starts, err := os.ReadFile(f.daemonStarts)
	if err != nil {
		t.Fatal(err)
	}
	return []map[string][]byte{
		taskfiles.Snapshot(t, f.td.Dir),
		taskfiles.Snapshot(t, filepath.Join(f.root, ".supervisor")),
		{f.daemonStarts: starts},
	}
}

func (f *savedPrivateCancelFixture) assertHistoryRetained(t *testing.T, before []map[string][]byte, response controlresponse.Envelope) {
	t.Helper()
	for _, files := range before {
		taskfiles.RequireUnchanged(t, files)
	}
	if _, err := os.Lstat(filepath.Join(f.root, ".supervisor", "migration.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("saved private cancel created a migration journal: %v", err)
	}
	records, err := f.td.ReadStopRecords()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Request == nil || response.Stop == nil || records[0].Request.RequestID != response.Stop.RequestID {
		t.Fatalf("cancel did not persist exactly its own stop request: records=%d response=%+v", len(records), response.Stop)
	}
	if records[0].Request.Supervisor != f.saved {
		t.Fatalf("stop request supervisor was not the immutable saved binding:\n got=%+v\nwant=%+v", records[0].Request.Supervisor, f.saved)
	}
}

func TestPublicCancelRemovesQueuedRowThroughReadySavedPrivatePair(t *testing.T) {
	fixture := newSavedPrivateCancelFixture(t, queueprotocol.StateQueued)
	before := fixture.snapshot(t)
	code, response := fixture.cancel(t)
	stop := response.Stop
	if code != 0 || stop == nil || !stop.Requested || !stop.Matched || !stop.Attempted || stop.Action != "remove" || stop.NumericTaskID == nil || *stop.NumericTaskID != 7 || stop.Acknowledged == nil || !*stop.Acknowledged {
		t.Fatalf("public cancel did not remove the queued saved private row: exit=%d stop=%+v error=%+v", code, stop, response.Error)
	}
	commands := fixture.commands(t)
	if got := strings.Count(commands, "A remove\n"); got != 1 || strings.Contains(commands, "A kill\n") || strings.Contains(commands, "A add\n") {
		t.Fatalf("public cancel queue commands = %q, want exactly one remove", commands)
	}
	fixture.assertHistoryRetained(t, before, response)
}

func TestPublicCancelObservesEndedRowThroughReadySavedPrivatePair(t *testing.T) {
	fixture := newSavedPrivateCancelFixture(t, queueprotocol.StateEnded)
	before := fixture.snapshot(t)
	code, response := fixture.cancel(t)
	stop := response.Stop
	if code != 0 || stop == nil || !stop.Requested || !stop.Matched || stop.Attempted || stop.ObservedState != string(queueprotocol.StateEnded) || stop.NumericTaskID == nil || *stop.NumericTaskID != 7 {
		t.Fatalf("public cancel did not observe the ended saved private row: exit=%d stop=%+v error=%+v", code, stop, response.Error)
	}
	commands := fixture.commands(t)
	if !strings.Contains(commands, "A status\n") || strings.Contains(commands, "A kill\n") || strings.Contains(commands, "A remove\n") || strings.Contains(commands, "A add\n") {
		t.Fatalf("ended-row cancel queue commands = %q, want observation without mutation", commands)
	}
	fixture.assertHistoryRetained(t, before, response)
}
