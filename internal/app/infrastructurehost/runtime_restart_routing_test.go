package infrastructurehost

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	supervisorfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// These retained completed records test real public readers/routing, not native
// births, current daemon readiness, or an execution outcome.
func seedRuntimeRoutingHistory(t *testing.T, store *taskdir.Store) (infrastructure.LaunchContext, infrastructure.RuntimeRestartReference, infrastructure.RuntimeRestartReference) {
	t.Helper()
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	boot, err := lifetime.BootID()
	if err != nil {
		t.Fatal(err)
	}
	selected := infrastructure.LaunchContext{
		Protocol: infrastructure.RecordProtocolVersion, Root: store.Root, RootID: store.RootID, OS: runtime.GOOS,
		ControlEnvironment: []string{}, MaintenanceEnvironment: []string{}, SupervisorExecutable: filepath.Join(store.Root, "pueue"),
	}
	contextRef, err := infrastructure.StageLaunchContext(t.Context(), store, selected)
	if err != nil {
		t.Fatal(err)
	}
	control, err := store.OpenInfrastructureContext(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	inputs := infrastructure.StartupInputs{
		Kind: infrastructure.StartupRootOwner, Root: store.Root, RootID: store.RootID, BootID: boot, RootDevice: pin.Device(), RootInode: pin.Inode(),
		Artifacts: infrastructure.Artifacts{Runner: canonicalTestExecutable(t)}, Context: contextRef,
	}
	first := infrastructure.StartupIntent{
		Protocol: infrastructure.RecordProtocolVersion, Sequence: 1, Epoch: strings.Repeat("a", 32), Inputs: inputs,
		AcceptedAt: time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano), Deadline: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano),
	}
	first.InputsSHA256, err = first.Inputs.Digest()
	if err != nil {
		t.Fatal(err)
	}
	from, err := infrastructure.ReferenceStartup(first)
	if err != nil {
		t.Fatal(err)
	}
	second := first
	second.Sequence = 2
	second.Epoch = strings.Repeat("b", 32)
	second.Inputs.Initial = infrastructure.InitialOperation{Kind: infrastructure.InitialRuntimeRestart, RestartFrom: from}
	second.Inputs.RuntimeProducer = "outside"
	second.InputsSHA256, err = second.Inputs.Digest()
	if err != nil {
		t.Fatal(err)
	}
	successor, err := infrastructure.ReferenceStartup(second)
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []infrastructure.StartupIntent{first, second} {
		if _, err = control.PutContext(t.Context(), fmt.Sprintf("intent-%020d.json", record.Sequence), record); err != nil {
			t.Fatal(err)
		}
	}
	return selected, infrastructure.RuntimeRestartReference{RootID: store.RootID, Startup: from}, infrastructure.RuntimeRestartReference{RootID: store.RootID, Startup: successor}
}

func writeRuntimeReadyReceipt(t *testing.T, store *taskdir.Store, binding task.SupervisorRef, from, successor infrastructure.RuntimeRestartReference) {
	t.Helper()
	fromToken, err := infrastructure.FormatRuntimeRestartReference(from)
	if err != nil {
		t.Fatal(err)
	}
	successorToken, err := infrastructure.FormatRuntimeRestartReference(successor)
	if err != nil {
		t.Fatal(err)
	}
	data, err := task.MarshalCanonical(struct {
		Schema  int `json:"schema_version"`
		Runtime struct {
			From      string             `json:"from"`
			Binding   task.SupervisorRef `json:"binding"`
			Phase     string             `json:"phase"`
			OldPID    int                `json:"old_pid"`
			OldStart  string             `json:"old_process_start"`
			Successor string             `json:"successor"`
			NewPID    int                `json:"new_pid"`
			NewStart  string             `json:"new_process_start"`
		} `json:"runtime_restart"`
	}{Schema: task.SchemaVersion, Runtime: struct {
		From      string             `json:"from"`
		Binding   task.SupervisorRef `json:"binding"`
		Phase     string             `json:"phase"`
		OldPID    int                `json:"old_pid"`
		OldStart  string             `json:"old_process_start"`
		Successor string             `json:"successor"`
		NewPID    int                `json:"new_pid"`
		NewStart  string             `json:"new_process_start"`
	}{fromToken, binding, "ready", 101, "recorded-old", successorToken, 202, "recorded-new"}})
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(store.Root, ".supervisor")
	if err = os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, filepath.Join(base, "bootstrap.pending"), data)
}

func TestRuntimeRestartRoutingCompletedReceiptNeverStartsAgain(t *testing.T) {
	fixture := newInfrastructureSavedBindingFixture(t, infrastructure.SavedBindingTaskMetadata, true)
	selected, from, successor := seedRuntimeRoutingHistory(t, fixture.store)
	writeRuntimeReadyReceipt(t, fixture.store, fixture.binding, from, successor)
	unsetAppInvocationOrigin(t)
	routing := NewRouting(CaptureInvocation(t.Context()), "/must-not-resolve/delegate-run")
	before := supervisorfixture.SnapshotStore(t, fixture.store.Root)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for range 2 {
		disposition, report, err := routing.RestartOwn(ctx, fixture.store, selected, from)
		if err != nil || report.Phase != infrastructure.RuntimeRestartReady || report.From != from.Startup || report.Successor != successor.Startup || disposition != (infrastructure.Disposition{}) {
			t.Fatalf("completed operation was replayed or claimed current readiness: %+v %+v %v", disposition, report, err)
		}
	}
	if !maps.Equal(before, supervisorfixture.SnapshotStore(t, fixture.store.Root)) {
		t.Fatal("completed receipt retry changed root or context history")
	}
}

func TestRuntimeRestartRoutingMissingReplacementRefusesBeforeContact(t *testing.T) {
	fixture := newInfrastructureSavedBindingFixture(t, infrastructure.SavedBindingTaskMetadata, true)
	selected, from, _ := seedRuntimeRoutingHistory(t, fixture.store)
	unsetAppInvocationOrigin(t)
	replacement := filepath.Join(fixture.store.Root, "missing-delegate-run")
	routing := NewRouting(CaptureInvocation(t.Context()), replacement)
	before := supervisorfixture.SnapshotStore(t, fixture.store.Root)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	disposition, report, err := routing.RestartOwn(ctx, fixture.store, selected, from)
	var missing *os.PathError
	if !errors.Is(err, os.ErrNotExist) || !errors.As(err, &missing) || missing.Path != replacement || disposition != (infrastructure.Disposition{}) || report != (infrastructure.RuntimeRestartReport{}) {
		t.Fatalf("missing replacement did not refuse before owner contact: %+v %+v %v", disposition, report, err)
	}
	if !maps.Equal(before, supervisorfixture.SnapshotStore(t, fixture.store.Root)) {
		t.Fatal("missing replacement staged context, accepted restart or changed root")
	}
}

func TestRuntimeRestartRoutingMissingReferencePreservesRoot(t *testing.T) {
	store := supervisorfixture.NewInspectionStore(t)
	selected := infrastructure.LaunchContext{Protocol: infrastructure.RecordProtocolVersion, Root: store.Root, RootID: store.RootID, OS: runtime.GOOS, ControlEnvironment: []string{}, MaintenanceEnvironment: []string{}, SupervisorExecutable: filepath.Join(store.Root, "pueue")}
	from := infrastructure.RuntimeRestartReference{RootID: store.RootID, Startup: infrastructure.StartupReference{Sequence: 1, Epoch: strings.Repeat("a", 32), IntentSHA256: strings.Repeat("b", 64)}}
	unsetAppInvocationOrigin(t)
	routing := NewRouting(CaptureInvocation(t.Context()), "/must-not-resolve/delegate-run")
	before := supervisorfixture.SnapshotStore(t, store.Root)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if disposition, report, err := routing.RestartOwn(ctx, store, selected, from); err == nil || disposition != (infrastructure.Disposition{}) || report != (infrastructure.RuntimeRestartReport{}) {
		t.Fatalf("missing startup became restart authority: %+v %+v %v", disposition, report, err)
	}
	if !maps.Equal(before, supervisorfixture.SnapshotStore(t, store.Root)) {
		t.Fatal("refused reference staged context or initialized supervisor")
	}
	if _, err := os.Lstat(pueue.PrivateConfigPath(store.Root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing reference provisioned private config: %v", err)
	}
}

func TestRuntimeRestartRoutingWaitsForReleasedLiveSuccessor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := newInfrastructureSavedBindingFixture(t, infrastructure.SavedBindingTaskMetadata, true)
		selected, from, successor := seedRuntimeRoutingHistory(t, fixture.store)
		seedReleasedLiveRoutingSuccessor(t, fixture.store, successor)
		reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), fixture.store.Root, predicate.Default())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if closeErr := reader.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
		reference, err := infrastructure.StageLaunchContext(t.Context(), fixture.store, selected)
		if err != nil {
			t.Fatal(err)
		}
		route := runtimeRestartRoute{from: from, resources: &infrastructureRoutingResources{target: fixture.store, reader: reader}, selection: infrastructureRoutingSelection{reference: reference}}
		before := supervisorfixture.SnapshotStore(t, fixture.store.Root)
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel()
		previous := infrastructure.PreparationOutcome{Condition: infrastructure.PreparationPending, RuntimeRestart: infrastructure.RuntimeRestartReport{From: from.Startup, Phase: infrastructure.RuntimeRestartSuccessorAccepted, Successor: successor.Startup}}
		observed, err := route.resumeSuccessor(ctx, previous, true)
		var pending *pueue.PrivateRuntimeRestartError
		if !errors.As(err, &pending) || pending.ReasonCode != "successor_owner_pending" || !errors.Is(err, context.DeadlineExceeded) || observed != previous {
			t.Fatalf("released live successor became a dial failure or election: %+v %v", observed, err)
		}
		if !maps.Equal(before, supervisorfixture.SnapshotStore(t, fixture.store.Root)) {
			t.Fatal("waiting for released live successor changed the root")
		}
	})
}

func seedReleasedLiveRoutingSuccessor(t *testing.T, store *taskdir.Store, successor infrastructure.RuntimeRestartReference) {
	t.Helper()
	lease, acquired, err := infrastructure.TryAcquireLease(t.Context(), filepath.Join(store.Root, ".infrastructure-owner.lock"))
	if err != nil || !acquired {
		t.Fatalf("fixture instance lease: %t %v", acquired, err)
	}
	if err = lease.Close(); err != nil {
		t.Fatal(err)
	}
	control, err := store.OpenInfrastructureContext(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	data, err := os.ReadFile(filepath.Join(store.Root, "infrastructure", fmt.Sprintf("intent-%020d.json", successor.Startup.Sequence)))
	if err != nil {
		t.Fatal(err)
	}
	var intent infrastructure.StartupIntent
	if err = task.DecodeStrict(data, &intent); err != nil {
		t.Fatal(err)
	}
	self, err := lifetime.ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	assumption := infrastructure.StartupAssumption{Startup: successor.Startup, Process: infrastructure.ProcessIdentity{PID: self.PID(), StartToken: self.StartToken()}, UID: os.Geteuid(), AssumedAt: intent.AcceptedAt}
	assumptionDigest, err := assumption.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	leaf := strconv.FormatUint(successor.Startup.Sequence, 36)
	publication := infrastructure.OwnerPublication{Protocol: infrastructure.RecordProtocolVersion, Startup: successor.Startup, AssumptionSHA256: assumptionDigest, Endpoint: infrastructure.EndpointIdentity{Path: filepath.Join(store.Root, strings.Repeat("0", 13-len(leaf))+leaf), DirectoryDev: pin.Device(), DirectoryInode: pin.Inode(), SocketDev: pin.Device(), SocketInode: 1}}
	publicationDigest, err := publication.Digest(intent, assumption)
	if err != nil {
		t.Fatal(err)
	}
	settled := struct {
		Protocol          int                             `json:"protocol"`
		Startup           infrastructure.StartupReference `json:"startup"`
		AssumptionSHA256  string                          `json:"assumption_sha256"`
		PublicationSHA256 string                          `json:"publication_sha256"`
		ObservedBootID    string                          `json:"observed_boot_id"`
		SettledAt         string                          `json:"settled_at"`
		Reason            string                          `json:"reason"`
	}{infrastructure.RecordProtocolVersion, successor.Startup, assumptionDigest, publicationDigest, intent.Inputs.BootID, time.Now().UTC().Format(time.RFC3339Nano), "serving-released"}
	if _, err = control.PutContext(t.Context(), fmt.Sprintf("assumption-%020d.json", successor.Startup.Sequence), assumption); err != nil {
		t.Fatal(err)
	}
	if _, err = control.PutContext(t.Context(), fmt.Sprintf("publication-%020d.json", successor.Startup.Sequence), publication); err != nil {
		t.Fatal(err)
	}
	if _, err = control.PutContext(t.Context(), fmt.Sprintf("settlement-%020d.json", successor.Startup.Sequence), settled); err != nil {
		t.Fatal(err)
	}
}

func TestRuntimeRestartCustodyDecisionRefusesOnlyExactUnavailable(t *testing.T) {
	from := infrastructure.RuntimeRestartReference{RootID: strings.Repeat("c", 32), Startup: infrastructure.StartupReference{Sequence: 2, Epoch: strings.Repeat("a", 32), IntentSHA256: strings.Repeat("b", 64)}}
	foreign := from
	foreign.Startup.Sequence = 3
	observedAt := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	observe := func(reference infrastructure.RuntimeRestartReference, custody infrastructure.RuntimeRestartCustody) infrastructure.RuntimeRestartPreflight {
		// Protocol 1 is the published runtime-restart wire version.
		return infrastructure.RuntimeRestartPreflight{Protocol: 1, From: reference, Custody: custody, ObservedAt: observedAt}
	}
	for _, custody := range []infrastructure.RuntimeRestartCustody{infrastructure.RuntimeRestartCustodyAvailable, infrastructure.RuntimeRestartCustodyUnknown} {
		if err := restartCustodyDecision(observe(from, custody), from); err != nil {
			t.Errorf("%s custody refused a fresh restart: %v", custody, err)
		}
	}
	err := restartCustodyDecision(observe(from, infrastructure.RuntimeRestartCustodyUnavailable), from)
	var refusal *pueue.PrivateRuntimeRestartError
	if !errors.As(err, &refusal) || refusal.ReasonCode != string(infrastructure.PreparationReasonRuntimeRestartCustodyUnavailable) || !errors.Is(err, infrastructure.ErrDaemonWaitCustody) || errors.Is(err, pueue.ErrPrivateRuntimeRestartPending) {
		t.Fatalf("unavailable custody was not the typed refusal: %v", err)
	}
	if err = restartCustodyDecision(observe(foreign, infrastructure.RuntimeRestartCustodyUnavailable), from); !errors.Is(err, infrastructure.ErrIdentity) || errors.As(err, &refusal) {
		t.Fatalf("foreign startup observation became a custody decision: %v", err)
	}
	undated := observe(from, infrastructure.RuntimeRestartCustodyUnavailable)
	undated.ObservedAt = "not-a-time"
	legacy := observe(from, infrastructure.RuntimeRestartCustodyUnavailable)
	legacy.Protocol = 0
	for _, invalid := range []infrastructure.RuntimeRestartPreflight{undated, legacy} {
		if err = restartCustodyDecision(invalid, from); err == nil || errors.As(err, &refusal) {
			t.Fatalf("invalid observation became a custody decision: %+v %v", invalid, err)
		}
	}
}
