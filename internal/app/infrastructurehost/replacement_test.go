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

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/savedfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/invocationorigin"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	supervisorfixturestore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// These retained completed records test real public readers/routing, not native
// births, current daemon readiness, or an execution outcome.
func seedRuntimeRoutingHistory(t *testing.T, store *taskdir.Store) (infralaunch.LaunchContext, infrarestart.RuntimeRestartReference, infrarestart.RuntimeRestartReference) {
	t.Helper()
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	selected := infralaunch.LaunchContext{
		Protocol: infraprotocol.RecordProtocolVersion, Root: store.Root, RootID: store.RootID, OS: runtime.GOOS,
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
	inputs := infrastartup.StartupInputs{
		Kind: infrastartup.StartupRootOwner, Root: store.Root, RootID: store.RootID, BootID: boot, RootDevice: pin.Device(), RootInode: pin.Inode(),
		Artifacts: infrastartup.Artifacts{Runner: applaunch.Executable(t)}, Context: contextRef,
	}
	first := infrastartup.StartupIntent{
		Protocol: infraprotocol.RecordProtocolVersion, Sequence: 1, Epoch: strings.Repeat("a", 32), Inputs: inputs,
		AcceptedAt: time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano), Deadline: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano),
	}
	first.InputsSHA256, err = first.Inputs.Digest()
	if err != nil {
		t.Fatal(err)
	}
	from, err := infrastartup.ReferenceStartup(first)
	if err != nil {
		t.Fatal(err)
	}
	second := first
	second.Sequence = 2
	second.Epoch = strings.Repeat("b", 32)
	second.Inputs.Initial = infrastartup.InitialOperation{Kind: infrastartup.InitialRuntimeRestart, RestartFrom: from}
	second.Inputs.RuntimeProducer = "outside"
	second.InputsSHA256, err = second.Inputs.Digest()
	if err != nil {
		t.Fatal(err)
	}
	successor, err := infrastartup.ReferenceStartup(second)
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []infrastartup.StartupIntent{first, second} {
		if _, err = control.PutContext(t.Context(), fmt.Sprintf("intent-%020d.json", record.Sequence), record); err != nil {
			t.Fatal(err)
		}
	}
	return selected, infrarestart.RuntimeRestartReference{RootID: store.RootID, Startup: from}, infrarestart.RuntimeRestartReference{RootID: store.RootID, Startup: successor}
}

func writeRuntimeReadyReceipt(t *testing.T, store *taskdir.Store, binding supervisorref.SupervisorRef, from, successor infrarestart.RuntimeRestartReference) {
	t.Helper()
	fromToken, err := infrarestart.FormatRuntimeRestartReference(from)
	if err != nil {
		t.Fatal(err)
	}
	successorToken, err := infrarestart.FormatRuntimeRestartReference(successor)
	if err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(struct {
		Schema  int `json:"schema_version"`
		Runtime struct {
			From      string                      `json:"from"`
			Binding   supervisorref.SupervisorRef `json:"binding"`
			Phase     string                      `json:"phase"`
			OldPID    int                         `json:"old_pid"`
			OldStart  string                      `json:"old_process_start"`
			Successor string                      `json:"successor"`
			NewPID    int                         `json:"new_pid"`
			NewStart  string                      `json:"new_process_start"`
		} `json:"runtime_restart"`
	}{Schema: task.SchemaVersion, Runtime: struct {
		From      string                      `json:"from"`
		Binding   supervisorref.SupervisorRef `json:"binding"`
		Phase     string                      `json:"phase"`
		OldPID    int                         `json:"old_pid"`
		OldStart  string                      `json:"old_process_start"`
		Successor string                      `json:"successor"`
		NewPID    int                         `json:"new_pid"`
		NewStart  string                      `json:"new_process_start"`
	}{fromToken, binding, "ready", 101, "recorded-old", successorToken, 202, "recorded-new"}})
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(store.Root, ".supervisor")
	if err = os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, filepath.Join(base, "bootstrap.pending"), data)
}

func TestRuntimeRestartRoutingCompletedReceiptNeverStartsAgain(t *testing.T) {
	fixture := savedfixture.New(t, infrabinding.SavedBindingTaskMetadata, true)
	selected, from, successor := seedRuntimeRoutingHistory(t, fixture.Store)
	writeRuntimeReadyReceipt(t, fixture.Store, fixture.Binding, from, successor)
	invocationorigin.Unset(t)
	routing := NewRouting(CaptureInvocation(t.Context()), "/must-not-resolve/delegate-run")
	before := supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	for range 2 {
		disposition, report, err := routing.RestartOwn(ctx, fixture.Store, selected, from)
		if err != nil || report.Phase != infrarestart.RuntimeRestartReady || report.From != from.Startup || report.Successor != successor.Startup || disposition != (infradisposition.Disposition{}) {
			t.Fatalf("completed operation was replayed or claimed current readiness: %+v %+v %v", disposition, report, err)
		}
	}
	if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)) {
		t.Fatal("completed receipt retry changed root or context history")
	}
}

func TestRuntimeRestartRoutingMissingReplacementRefusesBeforeContact(t *testing.T) {
	fixture := savedfixture.New(t, infrabinding.SavedBindingTaskMetadata, true)
	selected, from, _ := seedRuntimeRoutingHistory(t, fixture.Store)
	invocationorigin.Unset(t)
	replacement := filepath.Join(fixture.Store.Root, "missing-delegate-run")
	routing := NewRouting(CaptureInvocation(t.Context()), replacement)
	before := supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	disposition, report, err := routing.RestartOwn(ctx, fixture.Store, selected, from)
	var missing *os.PathError
	if !errors.Is(err, os.ErrNotExist) || !errors.As(err, &missing) || missing.Path != replacement || disposition != (infradisposition.Disposition{}) || report != (infrarestart.RuntimeRestartReport{}) {
		t.Fatalf("missing replacement did not refuse before owner contact: %+v %+v %v", disposition, report, err)
	}
	if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)) {
		t.Fatal("missing replacement staged context, accepted restart or changed root")
	}
}

func TestRuntimeRestartRoutingMissingReferencePreservesRoot(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	selected := infralaunch.LaunchContext{Protocol: infraprotocol.RecordProtocolVersion, Root: store.Root, RootID: store.RootID, OS: runtime.GOOS, ControlEnvironment: []string{}, MaintenanceEnvironment: []string{}, SupervisorExecutable: filepath.Join(store.Root, "pueue")}
	from := infrarestart.RuntimeRestartReference{RootID: store.RootID, Startup: infrastartup.StartupReference{Sequence: 1, Epoch: strings.Repeat("a", 32), IntentSHA256: strings.Repeat("b", 64)}}
	invocationorigin.Unset(t)
	routing := NewRouting(CaptureInvocation(t.Context()), "/must-not-resolve/delegate-run")
	before := supervisorfixturestore.SnapshotStore(t, store.Root)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if disposition, report, err := routing.RestartOwn(ctx, store, selected, from); err == nil || disposition != (infradisposition.Disposition{}) || report != (infrarestart.RuntimeRestartReport{}) {
		t.Fatalf("missing startup became restart authority: %+v %+v %v", disposition, report, err)
	}
	if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, store.Root)) {
		t.Fatal("refused reference staged context or initialized supervisor")
	}
	if _, err := os.Lstat(supervisorroot.ConfigPath(store.Root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing reference provisioned private config: %v", err)
	}
}

func TestRuntimeRestartRoutingWaitsForReleasedLiveSuccessor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := savedfixture.New(t, infrabinding.SavedBindingTaskMetadata, true)
		selected, from, successor := seedRuntimeRoutingHistory(t, fixture.Store)
		seedReleasedLiveRoutingSuccessor(t, fixture.Store, successor)
		reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), fixture.Store.Root, predicate.Default())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if closeErr := reader.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
		reference, err := infrastructure.StageLaunchContext(t.Context(), fixture.Store, selected)
		if err != nil {
			t.Fatal(err)
		}
		route := runtimeRestartRoute{from: from, resources: &infrastructureRoutingResources{target: fixture.Store, reader: reader}, selection: infrastructureRoutingSelection{reference: reference}}
		before := supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel()
		previous := infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationPending, RuntimeRestart: infrarestart.RuntimeRestartReport{From: from.Startup, Phase: infrarestart.RuntimeRestartSuccessorAccepted, Successor: successor.Startup}}
		observed, err := route.resumeSuccessor(ctx, previous, true)
		var pending *restartstate.PrivateRuntimeRestartError
		if !errors.As(err, &pending) || pending.ReasonCode != "successor_owner_pending" || !errors.Is(err, context.DeadlineExceeded) || observed != previous {
			t.Fatalf("released live successor became a dial failure or election: %+v %v", observed, err)
		}
		if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)) {
			t.Fatal("waiting for released live successor changed the root")
		}
	})
}

func seedReleasedLiveRoutingSuccessor(t *testing.T, store *taskdir.Store, successor infrarestart.RuntimeRestartReference) {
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
	var intent infrastartup.StartupIntent
	if err = controlrecord.DecodeStrict(data, &intent); err != nil {
		t.Fatal(err)
	}
	self, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	assumption := infrastartup.StartupAssumption{Startup: successor.Startup, Process: infrastartup.ProcessIdentity{PID: self.PID(), StartToken: self.StartToken()}, UID: os.Geteuid(), AssumedAt: intent.AcceptedAt}
	assumptionDigest, err := assumption.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	leaf := strconv.FormatUint(successor.Startup.Sequence, 36)
	publication := infrastartup.OwnerPublication{Protocol: infraprotocol.RecordProtocolVersion, Startup: successor.Startup, AssumptionSHA256: assumptionDigest, Endpoint: infrastartup.EndpointIdentity{Path: filepath.Join(store.Root, strings.Repeat("0", 13-len(leaf))+leaf), DirectoryDev: pin.Device(), DirectoryInode: pin.Inode(), SocketDev: pin.Device(), SocketInode: 1}}
	publicationDigest, err := publication.Digest(intent, assumption)
	if err != nil {
		t.Fatal(err)
	}
	settled := struct {
		Protocol          int                           `json:"protocol"`
		Startup           infrastartup.StartupReference `json:"startup"`
		AssumptionSHA256  string                        `json:"assumption_sha256"`
		PublicationSHA256 string                        `json:"publication_sha256"`
		ObservedBootID    string                        `json:"observed_boot_id"`
		SettledAt         string                        `json:"settled_at"`
		Reason            string                        `json:"reason"`
	}{infraprotocol.RecordProtocolVersion, successor.Startup, assumptionDigest, publicationDigest, intent.Inputs.BootID, time.Now().UTC().Format(time.RFC3339Nano), "serving-released"}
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
