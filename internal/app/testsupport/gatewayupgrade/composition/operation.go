package composition

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/connector"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/nativeprofile"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativepair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradedriver"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"
	processplacement "github.com/hishamkaram/delegation-layer/internal/lifetime/placement"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Native store, CLI preflight, resident, daemon and operation control are real.
// SDK and OS connector/GUI boundaries are doubled. Each App invocation captures
// its own authority; the GUI route does not reuse the parent's capture.
func NativeMaintenanceComposition(t *testing.T, bind gatewayupgrade.Bind) {
	t.Run("gui_routed", func(t *testing.T) { testGatewayUpgradeNativeComposition(t, bind, true) })
	if runtime.GOOS != "darwin" {
		t.Run("in_process", func(t *testing.T) { testGatewayUpgradeNativeComposition(t, bind, false) })
	}
}

func testGatewayUpgradeNativeComposition(t *testing.T, bind gatewayupgrade.Bind, guiRouted bool) {
	t.Helper()
	client, daemon := nativepair.Require(t)
	f := nativecli.New(t, client, daemon, filepath.Join("..", ".."))
	f.PrepareKeg(t)
	f.Build(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	f.EnsureOwner(t, ctx)
	t.Cleanup(func() { f.CloseQuietDrain(t) })
	originalOwner, originalDaemon := f.Preflight(t, ctx), f.ExecutionTarget(t, ctx)
	profile := nativeprofile.New(t, ctx, f.Root(), f.Base(), f.Bin())
	rootBytes := gatewayupgrade.ReadRoot(t, f)

	prepared := upgradedriver.Step(t, ctx, f.Root(), f.RootID(), f.Command, "", infraupgrade.UpgradeAwaitingInstallation, "ensure-owner", "--prepare-upgrade")
	operation := prepared.OperationID
	t.Cleanup(func() { gatewayupgrade.Close(ctx, t, f, operation) })
	if prepared.Mode != string(infraupgrade.UpgradeOperationRequired) {
		t.Fatal("public preparation did not retain the expected proactive operation")
	}

	services := connector.New(profile.Directory())
	response := gatewayupgrade.Run(t, ctx, f, profile, services, operation, guiRouted)
	gatewayupgrade.AssertCompletion(t, ctx, f, profile, services, response, operation)
	if !bytes.Equal(rootBytes, gatewayupgrade.ReadRoot(t, f)) {
		t.Fatal("Gateway maintenance rewrote the original Native root record")
	}
	if current := f.Preflight(t, ctx); current != originalOwner {
		t.Fatal("same-installation Gateway maintenance unnecessarily replaced the serving resident")
	}
	same, err := processidentity.SameProcess(originalDaemon, f.ExecutionTarget(t, ctx))
	if err != nil || same {
		t.Fatalf("authorized installation handoff did not start a fresh daemon: same=%t err=%v", same, err)
	}
	assertGatewayUpgradeCompletedReplayPreservesCurrentOperation(t, bind, ctx, f, profile, operation)
	t.Log("real App Gateway composition completed the same public Native operation; no provider task launched")
}

func assertGatewayUpgradeCompletedReplayPreservesCurrentOperation(t *testing.T, bind gatewayupgrade.Bind, ctx context.Context, f *nativecli.Fixture, profile *nativeprofile.Profile, completed string) {
	t.Helper()
	daemon := f.ExecutionTarget(t, ctx)
	prepared := upgradedriver.Step(t, ctx, f.Root(), f.RootID(), f.Command, "", infraupgrade.UpgradeAwaitingInstallation, "ensure-owner", "--prepare-upgrade")
	t.Cleanup(func() { gatewayupgrade.Close(ctx, t, f, prepared.OperationID) })
	if prepared.OperationID == completed {
		t.Fatal("new public preparation reused the completed operation")
	}
	before := observeGatewayUpgradeNativeReplay(t, ctx, f, prepared.OperationID, daemon)
	maintenance := bind(ctx, app.Dependencies{
		Environment: f.Environment(), RunnerExecutable: filepath.Join(f.Bin(), "delegate-run"), InitialSupervisorExecutable: f.Client(),
	})
	observed, err := maintenance.Ensure(ctx, nativeupgrade.NativeMaintenanceRequest{Root: f.Root(), ExpectedRoot: profile.Source().DelegateRootContext, OperationID: completed})
	if err != nil || observed.OperationID != completed || observed.Pending {
		t.Fatalf("completed exact operation replay failed while another operation is current: observed=%+v err=%v", observed, err)
	}
	requireGatewayUpgradeReplayCallerRefusal(t, bind, ctx, f, profile.Source().DelegateRootContext, completed)
	after := observeGatewayUpgradeNativeReplay(t, ctx, f, prepared.OperationID, daemon)
	if before.owner != after.owner || before.operation != after.operation || before.binding != after.binding || !os.SameFile(before.endpoint, after.endpoint) {
		t.Fatal("completed operation replay changed the current operation, resident or endpoint")
	}
}

func requireGatewayUpgradeReplayCallerRefusal(t *testing.T, bind gatewayupgrade.Bind, ctx context.Context, f *nativecli.Fixture, token, completed string) {
	t.Helper()
	for _, kind := range []string{"contained completed replay", "origin completed replay"} {
		t.Run(kind, func(t *testing.T) {
			want := error(processplacement.ErrTaskContained)
			if kind == "contained completed replay" {
				t.Setenv("DELEGATION_LAYER_PROCESS_SCOPE", "pg:"+strings.Repeat("d", 32))
			} else {
				origin, err := infraorigin.NewOrigin(f.Root(), f.RootID())
				if err != nil {
					t.Fatal(err)
				}
				environment, err := infraorigin.WithOrigin(nil, origin)
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range environment {
					key, value, _ := strings.Cut(entry, "=")
					t.Setenv(key, value)
				}
				want = infraprotocol.ErrOwnerRequest
			}
			maintenance := bind(ctx, app.Dependencies{Environment: f.Environment()})
			_, err := maintenance.Ensure(ctx, nativeupgrade.NativeMaintenanceRequest{Root: f.Root(), ExpectedRoot: token, OperationID: completed})
			if !errors.Is(err, want) {
				t.Fatalf("completed replay bypassed original caller refusal: %v", err)
			}
		})
	}
}

type gatewayUpgradeNativeReplay struct {
	owner     infrastartup.StartupReference
	operation upgradestate.PrivateUpgradeObservation
	binding   supervisorref.SupervisorRef
	endpoint  os.FileInfo
}

func observeGatewayUpgradeNativeReplay(t *testing.T, ctx context.Context, f *nativecli.Fixture, operation string, daemon processidentity.ProcessRef) gatewayUpgradeNativeReplay {
	t.Helper()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, f.Root(), predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	owner, err := infraclient.ProbeOwner(ctx, reader)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := reader.PinRootContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	observed, found, err := upgradeview.Observe(ctx, pin, upgradestate.UpgradeOperationID(operation))
	if err != nil || !found || observed.Completed || string(observed.OperationID) != operation {
		t.Fatalf("current Native operation unavailable: found=%t err=%v", found, err)
	}
	endpoint, err := os.Lstat(filepath.Join(f.Root(), ".supervisor", "run", "pueue.sock"))
	if err != nil {
		t.Fatal(err)
	}
	if present, observeErr := processwatch.ProcessPresent(daemon); observeErr != nil || !present {
		t.Fatalf("prepared current operation lost its exact existing daemon: present=%t err=%v", present, observeErr)
	}
	return gatewayUpgradeNativeReplay{owner: owner, operation: observed, binding: f.Binding(t), endpoint: endpoint}
}
