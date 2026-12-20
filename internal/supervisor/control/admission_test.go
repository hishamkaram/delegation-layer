package control_test

import (
	"context"
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	supervisorroutefixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/routefixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/schedulingreceipt"
	fixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// These production-store consumers prove admission selection and its durable
// gate. The finite clients and owned socket do not model a native daemon.
func TestControlRuntimeAdmissionReusesAuthorizedInstalledTransport(t *testing.T) {
	for _, damaged := range []string{"client", "daemon", "both", "historical-copy"} {
		t.Run(damaged, func(t *testing.T) {
			testControlRuntimeAdmissionInstalledTransport(t, damaged)
		})
	}
}

func testControlRuntimeAdmissionInstalledTransport(t *testing.T, damaged string) {
	t.Helper()
	fixture := newAdmissionRecoveryFixture(t, true)
	transport := controlfixture.ParentMigrationPair(t, fixture, "admission-transport")
	prepareAdmissionRecoveryDamage(t, &fixture, damaged)
	// Passive admission may reuse the replacement only after its runtime
	// capabilities have been authorized. Stale receipts are covered separately.
	want := fixture.Target
	if damaged == "client" || damaged == "both" || damaged == "historical-copy" {
		want.ClientExecutable = transport.ClientExecutable
	}
	if damaged != "client" {
		want.DaemonExecutable = transport.DaemonExecutable
	}

	want.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	want.ClientSHA256, want.DaemonSHA256 = "", ""
	writeAdmissionRecoveryScheduling(t, fixture, want)
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	calls := 0
	runtime := supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: installation.ExecutableLookup{InitialExecutable: transport.ClientExecutable}, Routing: admissionRecoveryNoRoute(&calls)}
	client, err := runtime.PreparePrivateAdmission(t.Context(), fixture.Store)
	requireCompatibleControlClient(t, client, err, fixture.Target, want)
	if calls != 0 {
		t.Fatalf("passive recovery contacted owner %d times", calls)
	}
	if _, err := os.Stat(filepath.Join(fixture.Store.Root, "historical-copy-executed")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("historical copied executable ran: %v", err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("passive admission changed generation, scheduling or historical-copy state")
	}
}

func TestControlRuntimeAdmissionHealthyPairIgnoresInvalidSelection(t *testing.T) {
	fixture := newAdmissionRecoveryFixture(t, true)
	lookup := installation.ExecutableLookup{AcceptedBootstrapPair: installation.BootstrapPair{Client: "invalid relative installation"}}
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: lookup}).PreparePrivateAdmission(t.Context(), fixture.Store)
	requireCompatibleControlClient(t, client, err, fixture.Target, fixture.Target)
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("healthy admission consulted or staged another installation")
	}
}

func TestControlRuntimeAdmissionUnavailableSelectionKeepsMigrationGuidance(t *testing.T) {
	fixture := newAdmissionRecoveryFixture(t, true)
	prepareAdmissionRecoveryDamage(t, &fixture, "client")
	lookup := installation.ExecutableLookup{InitialExecutable: filepath.Join(fixture.Store.Root, "missing-installation", "pueue")}
	calls := 0
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: lookup, Routing: admissionRecoveryNoRoute(&calls)}).PreparePrivateAdmission(t.Context(), fixture.Store)
	if client != nil {
		t.Fatal(privateadmission.ClosePrivateAdmissionTransition(client, errors.New("unavailable installation returned admission")))
	}
	if !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) || !errors.Is(err, queueprotocol.ErrBinding) || calls != 0 {
		t.Fatalf("optional installation absence changed refusal: routes=%d err=%v", calls, err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("unavailable transport changed durable state")
	}
}

func TestControlRuntimeAdmissionSelectionFaultIsNotOptionalAbsence(t *testing.T) {
	fixture := newAdmissionRecoveryFixture(t, true)
	prepareAdmissionRecoveryDamage(t, &fixture, "client")
	directory := fixturepaths.CanonicalTempDir(t)
	nonExecutable := filepath.Join(directory, "pueued")
	if err := os.WriteFile(nonExecutable, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	lookup := installation.ExecutableLookup{AcceptedBootstrapPair: installation.BootstrapPair{Client: filepath.Join(directory, "missing-pueue"), Daemon: nonExecutable}}
	calls := 0
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: lookup, Routing: admissionRecoveryNoRoute(&calls)}).PreparePrivateAdmission(t.Context(), fixture.Store)
	if client != nil {
		t.Fatal(privateadmission.ClosePrivateAdmissionTransition(client, errors.New("invalid installation returned admission")))
	}
	if !errors.Is(err, os.ErrNotExist) || !errors.Is(err, queueprotocol.ErrConfiguration) || !strings.Contains(err.Error(), "must be executable regular file") || errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) || calls != 0 {
		t.Fatalf("joined installation fault was hidden as optional absence: routes=%d err=%v", calls, err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("failed installation selection changed durable state")
	}
}

func TestControlRuntimeAdmissionPreliminaryFaultUsesCanonicalProbe(t *testing.T) {
	for _, fault := range []string{"empty-client", "empty-daemon", "stat-loop", "recorded-daemon-alias"} {
		t.Run(fault, func(t *testing.T) {
			testControlRuntimeAdmissionPreliminaryFault(t, fault)
		})
	}
}

func testControlRuntimeAdmissionPreliminaryFault(t *testing.T, fault string) {
	t.Helper()
	fixture := newAdmissionRecoveryFixture(t, true)
	prepareAdmissionRecoveryDamage(t, &fixture, fault)
	_, originalErr := privateadmission.ProbePrivateAdmissionSupervisor(t.Context(), fixture.Store, "", "", fixture.Options)
	if originalErr == nil {
		t.Fatal("fault fixture unexpectedly satisfies canonical admission")
	}
	calls := 0
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	lookup := installation.ExecutableLookup{AcceptedBootstrapPair: installation.BootstrapPair{Client: "invalid relative installation"}}
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: lookup, Routing: admissionRecoveryNoRoute(&calls)}).PreparePrivateAdmission(t.Context(), fixture.Store)
	if client != nil {
		t.Fatal(privateadmission.ClosePrivateAdmissionTransition(client, errors.New("malformed publication returned admission")))
	}
	if err == nil || err.Error() != originalErr.Error() || calls != 0 {
		t.Fatalf("preliminary observation replaced canonical fault: routes=%d err=%v want=%v", calls, err, originalErr)
	}
	if fault == "stat-loop" && (!errors.Is(err, syscall.ELOOP) || !errors.Is(err, queueprotocol.ErrBinding) || !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired)) {
		t.Fatalf("stat fault lost wrapped recovery guidance: %v", err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("preliminary fault changed durable state")
	}
}

func TestControlRuntimeAdmissionUnreadyTransportKeepsOriginalRefusal(t *testing.T) {
	for _, state := range []string{"stopped-endpoint", "missing-observation-lock"} {
		t.Run(state, func(t *testing.T) {
			fixture := newAdmissionRecoveryFixture(t, state != "stopped-endpoint")
			transport := controlfixture.ParentMigrationPair(t, fixture, "admission-transport")
			prepareAdmissionRecoveryDamage(t, &fixture, "client")
			switch state {
			case "missing-observation-lock":
				removeCompatibleControlExecutable(t, filepath.Join(fixture.Store.Root, ".supervisor", "task-observation.lock"))
			}
			calls := 0
			before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
			client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: installation.ExecutableLookup{InitialExecutable: transport.ClientExecutable}, Routing: admissionRecoveryNoRoute(&calls)}).PreparePrivateAdmission(t.Context(), fixture.Store)
			if client != nil {
				t.Fatal(privateadmission.ClosePrivateAdmissionTransition(client, errors.New("unready transport returned admission")))
			}
			if !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) || calls != 0 {
				t.Fatalf("unready fallback changed canonical refusal into routing: routes=%d err=%v", calls, err)
			}
			if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
				t.Fatal("unready fallback changed generation or scheduling evidence")
			}
		})
	}
}

func TestControlRuntimeAdmissionRuntimeReceiptMissRoutesOwner(t *testing.T) {
	fixture := newAdmissionRecoveryFixture(t, true)
	transport := controlfixture.ParentMigrationPair(t, fixture, "receipt-refresh")
	prepareAdmissionRecoveryDamage(t, &fixture, "both")
	calls := 0
	stopped := errors.New("owned receipt refresh pending")
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	routing := controlfixture.ControlRoutingFunc(func(context.Context, *taskdir.Store) (infradisposition.Disposition, error) {
		calls++
		return infradisposition.Disposition{}, stopped
	})
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: installation.ExecutableLookup{InitialExecutable: transport.ClientExecutable}, Routing: routing}).PreparePrivateAdmission(t.Context(), fixture.Store)
	if client != nil {
		t.Fatal(privateadmission.ClosePrivateAdmissionTransition(client, errors.New("owner refusal returned ready client")))
	}
	if calls != 1 || !errors.Is(err, stopped) {
		t.Fatalf("runtime receipt miss lost its owner: calls=%d err=%v", calls, err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("caller repaired scheduling instead of resident")
	}
}

func newAdmissionRecoveryFixture(t *testing.T, live bool) controlfixture.ParentMigrationFixture {
	t.Helper()
	fixture, _ := supervisorroutefixture.NewWarmContinuationFixture(t)
	base := filepath.Dir(fixture.Target.ConfigPath)
	if err := os.WriteFile(filepath.Join(base, "task-observation.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	writeAdmissionRecoveryScheduling(t, fixture, fixture.Target)
	if !live {
		return fixture
	}
	listener, err := net.Listen("unix", strings.TrimPrefix(fixture.Target.Endpoint, "unix:"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := listener.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return fixture
}

func writeAdmissionRecoveryScheduling(t *testing.T, fixture controlfixture.ParentMigrationFixture, binding supervisorref.SupervisorRef) {
	t.Helper()
	controlfixture.WriteContinuationFixtureRecord(t, filepath.Join(fixture.Store.Root, ".supervisor", "ordinary-scheduling.json"), schedulingreceipt.Record{
		SchemaVersion: task.SchemaVersion, Revision: schedulingreceipt.Revision, Supervisor: binding,
		StagedLaunch: pueue.StagedLaunchCapability{AddStashed: true, EnqueueByID: true},
	})
}

func prepareAdmissionRecoveryDamage(t *testing.T, fixture *controlfixture.ParentMigrationFixture, damaged string) {
	t.Helper()
	switch damaged {
	case "client", "daemon", "both":
		if damaged != "daemon" {
			removeCompatibleControlExecutable(t, fixture.Target.ClientExecutable)
		}
		if damaged != "client" {
			removeCompatibleControlExecutable(t, fixture.Target.DaemonExecutable)
		}
	case "empty-client":
		fixture.Target.ClientExecutable = ""
	case "empty-daemon":
		fixture.Target.DaemonExecutable = ""
	case "stat-loop":
		removeCompatibleControlExecutable(t, fixture.Target.ClientExecutable)
		if err := os.Symlink(fixture.Target.ClientExecutable, fixture.Target.ClientExecutable); err != nil {
			t.Fatal(err)
		}
	case "recorded-daemon-alias":
		transport := controlfixture.ParentMigrationPair(t, *fixture, "daemon-alias")
		removeCompatibleControlExecutable(t, fixture.Target.DaemonExecutable)
		if err := os.Symlink(transport.DaemonExecutable, fixture.Target.DaemonExecutable); err != nil {
			t.Fatal(err)
		}
	case "historical-copy":
		directory := filepath.Join(fixture.Store.Root, ".supervisor", "pueue-pair-"+strings.Repeat("a", 64))
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
		fixture.Target.ExecutableIdentity = ""
		fixture.Target.ClientSHA256, fixture.Target.DaemonSHA256 = strings.Repeat("b", 64), strings.Repeat("c", 64)
		fixture.Target.ClientExecutable, fixture.Target.DaemonExecutable = filepath.Join(directory, "pueue"), filepath.Join(directory, "pueued")
		fixture.Options.Environment = append(fixture.Options.Environment, "HISTORICAL_POISON_MARKER="+filepath.Join(fixture.Store.Root, "historical-copy-executed"))
		poison := "#!/bin/sh\n: >\"${HISTORICAL_POISON_MARKER:?missing owned poison marker}\"\nexit 99\n"
		fixtureexecutable.WriteExecutable(t, fixture.Target.ClientExecutable, poison)
		fixtureexecutable.WriteExecutable(t, fixture.Target.DaemonExecutable, poison)
	default:
		t.Fatalf("unknown admission fixture damage %q", damaged)
	}
	if damaged == "historical-copy" || damaged == "empty-client" || damaged == "empty-daemon" {
		controlfixture.WriteContinuationGeneration(t, *fixture, nil)
		writeAdmissionRecoveryScheduling(t, *fixture, fixture.Target)
	}
}

func admissionRecoveryNoRoute(calls *int) controlfixture.ControlRoutingFunc {
	return func(context.Context, *taskdir.Store) (infradisposition.Disposition, error) {
		*calls++
		return infradisposition.Disposition{}, errors.New("live admission must not route a preparation")
	}
}
