package pueue

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// savedBindingStatusPayload is the typed Pueue status wire fixture for one
// labelled default-group row.
type savedBindingStatusPayload struct {
	Tasks  map[string]savedBindingStatusJob   `json:"tasks"`
	Groups map[string]savedBindingStatusGroup `json:"groups"`
}

type savedBindingStatusGroup struct {
	Status        string `json:"status"`
	ParallelTasks int    `json:"parallel_tasks"`
}

type savedBindingStatusJob struct {
	ID              int64                     `json:"id"`
	CreatedAt       string                    `json:"created_at"`
	OriginalCommand string                    `json:"original_command"`
	Command         string                    `json:"command"`
	Path            string                    `json:"path"`
	Envs            map[string]string         `json:"envs"`
	Group           string                    `json:"group"`
	Dependencies    []int64                   `json:"dependencies"`
	Priority        int32                     `json:"priority"`
	Label           string                    `json:"label"`
	Status          savedBindingStatusVariant `json:"status"`
}

type savedBindingStatusVariant struct {
	Queued *savedBindingQueuedState `json:"Queued,omitempty"`
	Done   *savedBindingDoneState   `json:"Done,omitempty"`
}

type savedBindingQueuedState struct {
	EnqueuedAt string `json:"enqueued_at"`
}

type savedBindingDoneState struct {
	EnqueuedAt string `json:"enqueued_at"`
	Start      string `json:"start"`
	End        string `json:"end"`
	Result     string `json:"result"`
}

// savedPrivateBindingFixture is one live saved private pair with a task whose
// immutable meta, submission, and receipt carry the full private binding.
type savedPrivateBindingFixture struct {
	private    supervisorfixture.Paths
	saved      supervisorref.SupervisorRef
	task       *taskFixture
	submission *tasksubmit.SubmitRecord
	statusPath string
	killPath   string
	controlLog string
	options    Options
}

func newSavedPrivateBindingFixture(t *testing.T, state protocol.State) *savedPrivateBindingFixture {
	t.Helper()
	private := supervisorfixture.New(t)
	bound := bindPrivateForTest(t, private.StateRoot, private.ClientPath, private.DaemonPath)
	t.Cleanup(func() {
		if err := bound.Close(); err != nil {
			t.Error(err)
		}
	})
	privateRoot := filepath.Join(private.StateRoot, privatepath.SupervisorDirectory)
	fixture := &savedPrivateBindingFixture{
		private:    private,
		saved:      bound.Binding(),
		statusPath: filepath.Join(privateRoot, "test-status.json"),
		killPath:   filepath.Join(privateRoot, "test-kill-task-id"),
		controlLog: filepath.Join(privateRoot, "test-control-arguments"),
	}
	fixture.options = Options{
		ObservationTimeout: privateTestObservationTimeout,
		Environment:        append(os.Environ(), "PRIVATE_CONTROL_MARKER="+fixture.controlLog),
	}
	if fixture.saved.DaemonExecutable == "" || fixture.saved.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 || fixture.saved.DaemonSHA256 != "" || fixture.saved.ClientSHA256 != "" {
		t.Fatalf("private fixture binding lacks daemon provenance: %+v", fixture.saved)
	}
	if err := os.WriteFile(filepath.Join(privateRoot, "test-record-kill"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fixture.task = newTaskFixture(t, fixture.saved)
	fixture.submission = createSubmission(t, fixture.task, fixture.saved)
	writeSavedBindingStatus(t, fixture.statusPath, fixture.submission, 7, state)
	observation, err := bound.Reconcile(t.Context(), identityFromRecord(fixture.submission))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := observation.Receipt()
	if err != nil {
		t.Fatal(err)
	}
	if err = fixture.task.taskDir.RecordSupervisorReceipt(*receipt); err != nil {
		t.Fatal(err)
	}
	fixturefiles.Remove(t, fixture.controlLog)
	return fixture
}

func writeSavedBindingStatus(t *testing.T, path string, submission *tasksubmit.SubmitRecord, id int64, state protocol.State) {
	t.Helper()
	var status savedBindingStatusVariant
	switch state {
	case protocol.StateQueued:
		status.Queued = &savedBindingQueuedState{EnqueuedAt: queuefixture.StatusTime}
	case protocol.StateEnded:
		status.Done = &savedBindingDoneState{EnqueuedAt: queuefixture.StatusTime, Start: queuefixture.StatusTime, End: queuefixture.StatusTime, Result: "Success"}
	case protocol.StateUnknown, protocol.StateStashed, protocol.StateRunning:
		t.Fatalf("unsupported saved-binding status fixture state %q", state)
	}
	job := savedBindingStatusJob{
		ID: id, CreatedAt: queuefixture.StatusTime, OriginalCommand: "runner", Command: "runner", Path: filepath.Dir(path),
		Envs: map[string]string{}, Group: "default", Dependencies: []int64{},
		Label: identityFromRecord(submission).Label(), Status: status,
	}
	data, err := json.Marshal(savedBindingStatusPayload{
		Tasks:  map[string]savedBindingStatusJob{"7": job},
		Groups: map[string]savedBindingStatusGroup{"default": {Status: "Running"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *savedPrivateBindingFixture) bindSaved(t *testing.T) *Client {
	t.Helper()
	client, err := BindSaved(t.Context(), f.saved, f.options)
	if err != nil {
		t.Fatalf("BindSaved rejected the unchanged saved private pair: %v", errors.Join(err, client.CloseAfterPending(err)))
	}
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return client
}

// queueMutations counts each queue-mutating command the client fixture saw.
func (f *savedPrivateBindingFixture) queueMutations(t *testing.T) map[string]int {
	t.Helper()
	data, err := os.ReadFile(f.controlLog)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]int{}
	}
	if err != nil {
		t.Fatal(err)
	}
	mutations := map[string]int{}
	for _, argument := range strings.Fields(string(data)) {
		switch argument {
		case "kill", "remove", "add", "enqueue":
			mutations[argument]++
		}
	}
	return mutations
}

func (f *savedPrivateBindingFixture) assertNoQueueMutation(t *testing.T) {
	t.Helper()
	fixturefiles.AssertMissing(t, f.killPath)
	if mutations := f.queueMutations(t); len(mutations) != 0 {
		t.Fatalf("refused saved binding sent queue mutations: %v", mutations)
	}
}

func TestBindSavedAuthenticatesRecordedPrivateDaemon(t *testing.T) {
	fixture := newSavedPrivateBindingFixture(t, protocol.StateQueued)
	client := fixture.bindSaved(t)
	if client.Binding() != fixture.saved {
		t.Fatalf("saved private binding lost recorded provenance:\n got=%+v\nwant=%+v", client.Binding(), fixture.saved)
	}
	if client.RuntimeBinding() != fixture.saved {
		t.Fatalf("saved private runtime binding differs from the authenticated pair:\n got=%+v\nwant=%+v", client.RuntimeBinding(), fixture.saved)
	}
	supervisorfixture.AssertStarts(t, fixture.private.StateRoot, 1)
}

func TestBindSavedPrivateStopRemovesQueuedRowOnce(t *testing.T) {
	fixture := newSavedPrivateBindingFixture(t, protocol.StateQueued)
	client := fixture.bindSaved(t)
	permit := createStopPermit(t, fixture.task)
	result, err := client.Stop(t.Context(), permit)
	if releaseErr := permit.Release(); releaseErr != nil {
		t.Fatal(releaseErr)
	}
	if err != nil {
		t.Fatalf("saved private stop failed: result=%+v err=%v", result, err)
	}
	if !result.Requested || !result.Matched || !result.Attempted || result.Action != "remove" || result.ObservedState != protocol.StateQueued || result.NumericTaskID == nil || *result.NumericTaskID != 7 || result.Acknowledged == nil || !*result.Acknowledged {
		t.Fatalf("saved private stop did not remove the queued row: %+v", result)
	}
	if got := string(fixturefiles.Read(t, fixture.killPath)); got != "7\n" {
		t.Fatalf("saved private stop targeted %q, want exactly task 7", got)
	}
	if mutations := fixture.queueMutations(t); len(mutations) != 1 || mutations["remove"] != 1 {
		t.Fatalf("queued stop sent queue mutations %v, want exactly one remove", mutations)
	}
	supervisorfixture.AssertStarts(t, fixture.private.StateRoot, 1)
}

func TestBindSavedPrivateStopObservesEndedRowWithoutMutation(t *testing.T) {
	fixture := newSavedPrivateBindingFixture(t, protocol.StateEnded)
	client := fixture.bindSaved(t)
	permit := createStopPermit(t, fixture.task)
	result, err := client.Stop(t.Context(), permit)
	if releaseErr := permit.Release(); releaseErr != nil {
		t.Fatal(releaseErr)
	}
	if err != nil {
		t.Fatalf("saved private stop of an ended row failed: result=%+v err=%v", result, err)
	}
	if !result.Requested || !result.Matched || result.Attempted || result.ObservedState != protocol.StateEnded || result.NumericTaskID == nil || *result.NumericTaskID != 7 {
		t.Fatalf("saved private stop did not observe the ended row: %+v", result)
	}
	fixture.assertNoQueueMutation(t)
}

func TestBindSavedPrivateRefusesMissingRecordedDaemon(t *testing.T) {
	fixture := newSavedPrivateBindingFixture(t, protocol.StateQueued)
	fixturefiles.Remove(t, fixture.private.DaemonPath)
	client, err := BindSaved(t.Context(), fixture.saved, fixture.options)
	if client == nil {
		t.Fatal("BindSaved discarded its bound client after daemon authentication failed")
	}
	if closeErr := client.CloseAfterPending(err); closeErr != nil {
		t.Fatal(closeErr)
	}
	if !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("missing recorded private daemon error = %v, want ErrBinding", err)
	}
	fixture.assertNoQueueMutation(t)
	supervisorfixture.AssertStarts(t, fixture.private.StateRoot, 1)
}

func TestBindSavedPrivateCompatibleInstalledUpdatePreservesCanonicalGeneration(t *testing.T) {
	for _, role := range []string{"client", "daemon"} {
		t.Run(role, func(t *testing.T) {
			fixture := newSavedPrivateBindingFixture(t, protocol.StateQueued)
			path := fixture.private.ClientPath
			if role == "daemon" {
				path = fixture.private.DaemonPath
			}
			fixturefiles.Append(t, path, "\n# compatible installed update\n")
			client := fixture.bindSaved(t)
			if client.Binding() != fixture.saved {
				t.Fatalf("compatible update changed canonical generation: %+v", client.Binding())
			}
			observation, err := client.Reconcile(t.Context(), identityFromRecord(fixture.submission))
			if err != nil || !observation.Matched || observation.State != protocol.StateQueued {
				t.Fatalf("compatible update lost queue observation: %+v %v", observation, err)
			}
			fixture.assertNoQueueMutation(t)
			fixture.assertCompatibleInstalledStop(t, client)
			supervisorfixture.AssertStarts(t, fixture.private.StateRoot, 1)
		})
	}
}

func (f *savedPrivateBindingFixture) assertCompatibleInstalledStop(t *testing.T, client *Client) {
	t.Helper()
	permit := createStopPermit(t, f.task)
	result, stopErr := client.Stop(t.Context(), permit)
	if releaseErr := permit.Release(); releaseErr != nil {
		t.Fatal(releaseErr)
	}
	if stopErr != nil || !result.Matched || !result.Attempted || result.NumericTaskID == nil || *result.NumericTaskID != 7 {
		t.Fatalf("compatible installed client could not control recorded row: %+v %v", result, stopErr)
	}
	if mutations := f.queueMutations(t); len(mutations) != 1 || mutations["remove"] != 1 {
		t.Fatalf("compatible update changed mutation count: %v", mutations)
	}
}

func TestBindSavedLegacyPrivateWithoutDaemonKeepsClientOnlyBinding(t *testing.T) {
	fixture := newSavedPrivateBindingFixture(t, protocol.StateQueued)
	legacy := fixture.saved
	legacy.DaemonExecutable, legacy.DaemonSHA256 = "", ""
	client, err := BindSaved(t.Context(), legacy, fixture.options)
	if err != nil {
		t.Fatalf("legacy private saved binding was rejected: %v", errors.Join(err, client.CloseAfterPending(err)))
	}
	defer func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if client.Binding() != legacy || client.RuntimeBinding() != legacy {
		t.Fatalf("legacy private saved binding changed:\n got=%+v\nwant=%+v", client.Binding(), legacy)
	}
}

func TestBindSavedExternalRefIgnoresUnavailableRecordedDaemon(t *testing.T) {
	fake := newFakeSupervisor(t, "normal")
	saved := fake.client.Binding()
	saved.DaemonExecutable = filepath.Join(filepath.Dir(fake.configPath), "missing-pueued")
	client, err := BindSaved(t.Context(), saved, Options{ObservationTimeout: DefaultObservationTimeout, Environment: fake.environment})
	if err != nil {
		t.Fatalf("external saved binding required its recorded daemon: %v", errors.Join(err, client.CloseAfterPending(err)))
	}
	defer func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if got := client.Binding(); got != saved || client.RuntimeBinding() != fake.client.Binding() {
		t.Fatalf("external saved observation changed:\n got=%+v\nwant=%+v", got, fake.client.Binding())
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if readyErr := client.Ready(ctx); readyErr != nil {
		t.Fatalf("external saved binding lost its read-only observation: %v", readyErr)
	}
}

func TestBindSavedPrivatePendingVersionProbeRetainsOwnerWithoutAttach(t *testing.T) {
	fixture := newSavedPrivateBindingFixture(t, protocol.StateQueued)
	supervisorfixture.WriteExecutable(t, fixture.private.ClientPath, bindingProbePendingTestScript+supervisorfixture.Client)
	base := filepath.Join(fixture.private.StateRoot, privatepath.SupervisorDirectory)
	gate := newStopIdentityLeaseTestGate(t, base, "saved-private-version")
	options := fixture.options
	options.Environment = append(append([]string{}, fixture.options.Environment...), "BINDING_PROBE_GATE="+filepath.Join(base, "saved-private-version"))
	options.ObservationTimeout = 10 * time.Second
	owner, probeErr := detachBindingProbePendingTest(t, gate, func(ctx context.Context) (*Client, error) {
		return BindSaved(ctx, fixture.saved, options)
	})
	if owner == nil {
		t.Fatal("saved private BindSaved discarded the owner of its pending version probe")
	}
	pending := requireBindingProbePendingTestHandle(t, probeErr, "--version")
	if errors.Is(probeErr, protocol.ErrBinding) || owner.Binding().DaemonExecutable != "" || owner.Binding().DaemonSHA256 != "" {
		t.Fatalf("pending version probe was classified or attached: binding=%+v err=%v", owner.Binding(), probeErr)
	}
	completeBindingProbePendingTest(t, gate, pending)
	fixture.assertNoQueueMutation(t)
}
