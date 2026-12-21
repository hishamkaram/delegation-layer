package inspection

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/connector"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/inspectionstate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/nativeprofile"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/retained"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativepair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradedriver"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Both installations are built from source in their owned kegs. The Native
// store, resident, daemon, inspection group and handoff are real. Only the SDK
// profile and OS connector/GUI edges use the existing composition doubles.
func CompletesExistingInspectionGroup(t *testing.T) {
	client, daemon := nativepair.Require(t)
	f := nativecli.New(t, client, daemon, filepath.Join("..", ".."))
	oldBin, newBin := buildGatewayInspectionUpgradeKegs(t, f)
	f.SelectBin(oldBin)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	f.EnsureOwner(t, ctx)
	t.Cleanup(func() { f.CloseQuietDrain(t) })
	prior := f.Binding(t)
	inspectionstate.Establish(t, ctx, f, prior)

	f.SelectBin(newBin)
	profile := nativeprofile.New(t, ctx, f.Root(), f.Base(), f.Bin())
	profile.SeedExecutable(filepath.Join(oldBin, "delegate"))
	services := connector.New(profile.Directory())
	prepared := upgradedriver.Step(t, ctx, f.Root(), f.RootID(), f.Command, "", infraupgrade.UpgradeAwaitingInstallation, "ensure-owner", "--prepare-upgrade")
	t.Cleanup(func() { gatewayupgrade.Close(ctx, t, f, prepared.OperationID) })
	response := gatewayupgrade.Run(t, ctx, f, profile, services, prepared.OperationID, true)
	gatewayupgrade.AssertCompletion(t, ctx, f, profile, services, response, prepared.OperationID)
	f.Preflight(t, ctx) // Retain the current resident for canonical fixture cleanup.
	current := f.Binding(t)
	if prior.ConfigDigest == current.ConfigDigest {
		t.Fatal("two-keg handoff did not change the installed callback configuration")
	}
	active := f.ExecutionTarget(t, ctx)
	inspectionstate.AssertReady(t, ctx, f, prior, current)
	if same, err := processidentity.SameProcess(active, f.ExecutionTarget(t, ctx)); err != nil || !same {
		t.Errorf("post-upgrade inspection validation started another daemon: same=%t err=%v", same, err)
	}
	gatewayupgrade.RequireJournal(t, ctx, f, prepared.OperationID)
}

// The private handoff and daemon lifecycle are actual Native work. Only the
// stale prior inspection request is historical DATA, representing the old
// private-completed/derived-edge-not-yet-published boundary without erasing any
// inspection history or inventing process closure.
func ReadiesCompletedCurrentGenerationAfterDaemonStop(t *testing.T, bind gatewayupgrade.Bind) {
	client, daemon := nativepair.Require(t)
	f := nativecli.New(t, client, daemon, filepath.Join("..", ".."))
	oldBin, newBin := buildGatewayInspectionUpgradeKegs(t, f)
	f.SelectBin(oldBin)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	f.EnsureOwner(t, ctx)
	t.Cleanup(func() { f.CloseQuietDrain(t) })
	prior := f.Binding(t)
	f.SelectBin(newBin)
	prepared := upgradedriver.Step(t, ctx, f.Root(), f.RootID(), f.Command, "", infraupgrade.UpgradeAwaitingInstallation, "ensure-owner", "--prepare-upgrade")
	t.Cleanup(func() { gatewayupgrade.Close(ctx, t, f, prepared.OperationID) })
	profile := nativeprofile.New(t, ctx, f.Root(), f.Base(), f.Bin())
	profile.SeedExecutable(filepath.Join(oldBin, "delegate"))
	completeGatewayInspectionPrivateOperation(t, bind, ctx, f, profile, prepared.OperationID)
	f.Preflight(t, ctx)
	inspectionstate.Seed(t, ctx, f, prior)
	history := inspectionstate.History(t, f)
	stopped := f.ExecutionTarget(t, ctx)
	if err := f.CloseObservedDaemon(ctx); err != nil {
		t.Fatal(err)
	}
	services := connector.New(profile.Directory())
	response := retained.Run(t, ctx, f, profile, services, prepared.OperationID)
	gatewayupgrade.AssertCompletion(t, ctx, f, profile, services, response, prepared.OperationID)
	active := f.ExecutionTarget(t, ctx)
	if same, err := processidentity.SameProcess(stopped, active); err != nil || same {
		t.Fatalf("ReadyCurrent did not recover stopped target through ordinary owner: same=%t err=%v", same, err)
	}
	inspectionstate.AssertReady(t, ctx, f, prior, f.Binding(t))
	assertGatewayReadyCurrentReplay(t, bind, ctx, f, profile, prepared.OperationID, active)
	if !bytes.Equal(history, inspectionstate.History(t, f)) {
		t.Fatal("current-admission readiness rewrote A/history")
	}
}

func completeGatewayInspectionPrivateOperation(t *testing.T, bind gatewayupgrade.Bind, ctx context.Context, f *nativecli.Fixture, profile *nativeprofile.Profile, operation string) {
	t.Helper()
	maintenance := bind(ctx, app.Dependencies{Environment: f.Environment(), RunnerExecutable: filepath.Join(f.Bin(), "delegate-run"), InitialSupervisorExecutable: f.Client()})
	ticks := time.NewTicker(upgradedriver.PollCadence)
	defer ticks.Stop()
	for {
		observed, err := maintenance.Ensure(ctx, nativeupgrade.NativeMaintenanceRequest{Root: f.Root(), ExpectedRoot: profile.Source().DelegateRootContext, OperationID: operation})
		if observed.OperationID != operation {
			t.Fatalf("setup replaced exact A: %+v %v", observed, err)
		}
		if err == nil && !observed.Pending {
			gatewayupgrade.RequireJournal(t, ctx, f, operation)
			return
		}
		if !errors.Is(err, nativeupgrade.ErrNativeUpgradePending) || !prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, nativeupgrade.ErrNativeUpgradePending) }) {
			t.Fatalf("exact-A setup returned a hard fault: %+v %v", observed, err)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticks.C:
		}
	}
}

func assertGatewayReadyCurrentReplay(t *testing.T, bind gatewayupgrade.Bind, ctx context.Context, f *nativecli.Fixture, profile *nativeprofile.Profile, operation string, active processidentity.ProcessRef) {
	t.Helper()
	// Same-target publication DATA represents an interrupted publication after
	// the actual ordinary restart. It invents neither birth nor process closure.
	publication := filepath.Join(f.Root(), ".supervisor", "identity.pending.json")
	data, err := controlrecord.MarshalCanonical(struct {
		SchemaVersion int                         `json:"schema_version"`
		Binding       supervisorref.SupervisorRef `json:"binding"`
	}{task.SchemaVersion, f.Binding(t)})
	if err != nil {
		t.Fatal(err)
	}
	if err = pueue.WithExistingBootstrapLockContext(ctx, f.Root(), func(context.Context) error {
		file, createErr := os.OpenFile(publication, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if createErr != nil {
			return createErr
		}
		_, writeErr := file.Write(data)
		return errors.Join(writeErr, file.Close())
	}); err != nil {
		t.Fatal(err)
	}
	maintenance := bind(ctx, app.Dependencies{Environment: f.Environment(), RunnerExecutable: filepath.Join(f.Bin(), "delegate-run"), InitialSupervisorExecutable: f.Client()})
	observed, err := maintenance.Ensure(ctx, nativeupgrade.NativeMaintenanceRequest{Intent: nativeupgrade.NativeMaintenanceReadyCurrent, Root: f.Root(), ExpectedRoot: profile.Source().DelegateRootContext, OperationID: operation})
	if err != nil || observed.OperationID != operation || observed.Pending {
		t.Fatalf("explicit ReadyCurrent replay failed: observed=%+v err=%v", observed, err)
	}
	if same, err := processidentity.SameProcess(active, f.ExecutionTarget(t, ctx)); err != nil || !same {
		t.Fatalf("healthy ReadyCurrent created another birth: same=%t err=%v", same, err)
	}
	if _, err := os.Lstat(publication); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ReadyCurrent did not settle exact current publication: %v", err)
	}
}

func buildGatewayInspectionUpgradeKegs(t *testing.T, f *nativecli.Fixture) (string, string) {
	t.Helper()
	oldBin := filepath.Join(f.Base(), "predecessor-keg", "bin")
	if err := os.MkdirAll(oldBin, 0o700); err != nil {
		t.Fatal(err)
	}
	f.SelectBin(oldBin)
	f.Build(t)
	f.PrepareKeg(t)
	f.Build(t)
	return oldBin, f.Bin()
}
