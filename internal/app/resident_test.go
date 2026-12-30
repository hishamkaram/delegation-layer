package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/retargetsocket"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskimage"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/residentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/warmhost"
	"github.com/hishamkaram/delegation-layer/internal/predicate"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisormigration"

	maintenancetransport "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/transport"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationqueue"

	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// The resident birth, inherited lease, Unix authentication, canonical real-store
// maintenance authorizer, classifier, client reconstruction and public
// projection are exercised here. The EntryHost migration port supplies only
// the real authorizer's refusal, without attempting a private handoff.
// Pueue is an owned component script; this is not native Pueue or managed-image
// eligibility proof. Initial WarmReuse and test-image validation use the
// existing component host. No provider work is dispatched.
func TestSupervisorMigrationTransportKeepsClosureOnlyGuidance(t *testing.T) {
	result, fixture := runMaintenanceTransportMigration(t, queueprotocol.StateEnded)
	if result.code != 1 || !errors.Is(result.err, grouprecord.ErrGroupMigrationBusy) {
		t.Fatalf("resident did not return the canonical maintenance refusal: code=%d error=%v", result.code, result.err)
	}
	assertSupervisorClosureDiagnostic(t, result, fixture.req.TaskID)
	if result.response.SupervisorControl.DiagnosticSnapshotAt == "" {
		t.Fatal("routed refusal did not retain its later canonical task diagnostic")
	}
	public := maintenanceTransportJSON(t, result)
	if public.SupervisorControl.ReasonCode == "active_work" || strings.Contains(public.Error, "Wait for queued or running work") {
		t.Errorf("resident transport invented queue activity for a closure-only blocker: control=%+v error=%q", public.SupervisorControl, public.Error)
	}
}

func TestSupervisorMigrationTransportPreservesPositiveQueueGuidance(t *testing.T) {
	result, fixture := runMaintenanceTransportMigration(t, queueprotocol.StateRunning)
	if result.code != 1 || !errors.Is(result.err, pueue.ErrPrivateSupervisorMigrationBusy) {
		t.Fatalf("resident did not retain canonical positive queue activity: code=%d error=%v", result.code, result.err)
	}
	control := result.response.SupervisorControl
	if control.ActiveWork != "present" || control.MigrationReadiness != "blocked" || control.NextAction != "wait_for_legacy_work" || control.DiagnosticSnapshotAt == "" || control.FirstBlocker == nil {
		t.Fatalf("positive queue diagnostic was lost: %+v", control)
	}
	if blocker := control.FirstBlocker; blocker.Kind != "queue" || blocker.TaskID != fixture.req.TaskID || blocker.ReasonCode != "queue_work_present" {
		t.Fatalf("positive queue diagnostic lost its exact row: %+v", blocker)
	}
	public := maintenanceTransportJSON(t, result)
	if public.SupervisorControl.ReasonCode != "active_work" || !strings.Contains(public.Error, "Wait for queued or running work") {
		t.Errorf("transport lost positive queue guidance: control=%+v error=%q", public.SupervisorControl, public.Error)
	}
}

func runMaintenanceTransportMigration(t *testing.T, state queueprotocol.State) (commandResult, *historicalSupervisorFixture) {
	t.Helper()
	fixture := newMaintenanceTransportFixture(t)
	if state == queueprotocol.StateEnded {
		historicalqueue.Ended(t, fixture.statusPath, fixture.req, fixture.receipt.NumericTaskID)
	} else if state != queueprotocol.StateRunning {
		t.Fatalf("unsupported transport fixture state %q", state)
	}
	before := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	deps := fixture.dependencies()
	deps.InitialSupervisorExecutable = fixture.clientA
	deps.RunnerExecutable = applaunch.Executable(t)
	residentfixture.Maintenance(t, fixture.root, fixture.store, func() predicate.Registry { return deps.storeDependencies().registry() }, fixture.component.TrackPending)
	origin, err := infraorigin.NewOrigin(fixture.root, fixture.store.RootID)
	if err != nil {
		t.Fatal(err)
	}
	environment, err := infraorigin.WithOrigin(nil, origin)
	if err != nil {
		t.Fatal(err)
	}
	_, value, found := strings.Cut(environment[0], "=")
	if !found {
		t.Fatal("canonical origin has no environment value")
	}
	t.Setenv(infraorigin.OriginEnvironment, value)
	deps.invocationSource = infrastructurehost.CaptureInvocation(t.Context())
	result := supervisorMigrate(fixture.root, deps, supervisorview.New("migrate"))
	if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(before, after) {
		t.Error("refused resident migration changed the original task evidence")
	}
	return result, fixture
}

func maintenanceTransportJSON(t *testing.T, result commandResult) controlresponse.Envelope {
	t.Helper()
	var output bytes.Buffer
	if err := responsejson.WriteResponse(&output, "supervisor", &result.response, result.err); err != nil {
		t.Fatal(err)
	}
	var public controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &public); err != nil {
		t.Fatal(err)
	}
	return public
}

func newMaintenanceTransportFixture(t *testing.T) *historicalSupervisorFixture {
	t.Helper()
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	preparePrivateMaintenanceStatusObservation(t, fixture)
	fixture.options.PrivateMigrationAuthorizer = migrationqueue.Authorize
	generationrecord.WriteGroup(t, fixture.store, fixture.predecessor)
	configPath := supervisorroot.ConfigPath(fixture.root)
	original := testfile.Read(t, configPath)
	// Restoration precedes the observation helper's daemon cleanup.
	t.Cleanup(func() {
		if err := os.WriteFile(configPath, original, 0o600); err != nil {
			t.Error(err)
		}
	})
	if err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(context.Context) error {
		return os.WriteFile(configPath, retargetsocket.Config(t, original, fixture.predecessor), 0o600)
	}); err != nil {
		t.Fatal(err)
	}
	return fixture
}

type maintenanceTransportHost struct{ warmhost.Host }

func (maintenanceTransportHost) MigrateOwnRoot(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, _ infrastructure.ResidentGuards, _ infrastructure.DaemonWaitOwner) (disposition infradisposition.Disposition, report infrapreparation.ManualMigrationReport, resultErr error) {
	store, err := openNativeSupervisorStore(ctx, selected.Root)
	if err != nil {
		return disposition, report, err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	binding, found, err := bindingrecord.Read(store.Root)
	if err != nil || !found {
		return disposition, report, errors.Join(err, infraorigin.ErrIdentity)
	}
	options := pueue.Options{
		ControlOwnerExecutable: operation.Artifacts().Runner, Environment: selected.ControlEnvironment,
		ObservationTimeout: pueue.DefaultObservationTimeout, WaitForPendingClose: true,
	}
	client, err := maintenancetransport.OpenClient(ctx, store, binding, selected.SupervisorExecutable, filepath.Join(filepath.Dir(selected.SupervisorExecutable), "pueued"), options)
	owner, err := supervisorclient.AcquireClient(client, err)
	defer func() { resultErr = errors.Join(resultErr, owner.CloseAfterPending(resultErr)) }()
	if err != nil {
		return disposition, report, err
	}
	snapshot, err := owner.Client().Snapshot(ctx)
	if err != nil {
		return disposition, report, err
	}
	cause := pueue.WithBootstrapLockContext(ctx, store.Root, func(locked context.Context) error {
		return migrationqueue.Authorize(locked, store.Root, binding, snapshot.Jobs)
	})
	projected, _, projectedErr := supervisormigration.Failure(supervisorview.New("migrate"), cause)
	if projectedErr == nil {
		return disposition, report, infraorigin.ErrIdentity
	}
	report, err = supervisormigration.Report(projected)
	return disposition, report, errors.Join(cause, err)
}

func (maintenanceTransportHost) ClassifyPreparation(cause error) infrapreparation.PreparationFailure {
	return nativeInfrastructureHost().ClassifyPreparation(cause)
}

func TestSupervisorMaintenanceTransportResidentProcess(t *testing.T) {
	for index, arg := range os.Args {
		if arg != "--maintenance-transport-resident" {
			continue
		}
		ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
		defer cancel()
		handled, err := infrastructure.RunOwnerMode(ctx, os.Args[index+1:], maintenanceTransportHost{})
		if !handled || err != nil {
			t.Fatalf("maintenance resident: handled=%t error=%v", handled, err)
		}
		return
	}
}
