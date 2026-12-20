package admission

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/connector"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/launcher"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/nativeprofile"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/privatearea"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativepair"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"
	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"
	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Native capability/status commands and App maintenance are real. Only the SDK
// profile and service/GUI edges use the existing composition doubles. An eager
// ordinary Ensure would initialize this root and fail the independent final
// public not_initialized observation and unchanged private-state assertions.
func PreservesUninitializedNativeRoot(t *testing.T, bind gatewayupgrade.Bind) {
	client, daemon := nativepair.Require(t)
	installation := nativecli.New(t, client, daemon, filepath.Join("..", ".."))
	installation.Build(t)
	for _, kind := range []string{"absent", "malformed_journal", "wrong_type", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			testGatewayCurrentAdmissionRoot(t, bind, installation, client, daemon, kind)
		})
	}
}

func testGatewayCurrentAdmissionRoot(t *testing.T, bind gatewayupgrade.Bind, installation *nativecli.Fixture, client, daemon, kind string) {
	t.Helper()
	f := installation.UninitializedRoot(t, client, daemon)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	profile := nativeprofile.New(t, ctx, f.Root(), f.Base(), f.Bin())
	original := profile.Source()
	privatearea.Seed(t, f, kind)
	before := privatearea.Snapshot(t, f.Root())
	if kind == "absent" && len(before) != 0 {
		t.Fatal("fixture already contains private supervisor state")
	}
	rootBytes := gatewayupgrade.ReadRoot(t, f)
	services := connector.New(profile.Directory())
	if kind == "absent" {
		assertGatewayUninitializedUpgrade(t, ctx, f, profile, services)
	} else {
		requireGatewayCurrentPrivateFault(t, bind, ctx, f, profile.Source().DelegateRootContext, kind)
		runGatewayCurrentAdmissionRefusal(t, ctx, f, profile, services)
		if profile.Migrated() || profile.Updated() || profile.Source().InstallationSelection() != original.InstallationSelection() || !slices.Equal(profile.Source().WorkspaceIDs, original.WorkspaceIDs) {
			t.Fatal("invalid private state reached SDK migration or installation commit")
		}
		if !services.OnlyUninstalled(original.DelegateExecutable) {
			t.Fatal("invalid private state resumed the connector service")
		}
	}
	assertGatewayCurrentInfrastructureAbsent(t, ctx, f)
	if !bytes.Equal(rootBytes, gatewayupgrade.ReadRoot(t, f)) || !maps.Equal(before, privatearea.Snapshot(t, f.Root())) {
		t.Fatal("Gateway upgrade initialized or changed private Native state or the original root record")
	}
}

func assertGatewayUninitializedUpgrade(t *testing.T, ctx context.Context, f *nativecli.Fixture, profile *nativeprofile.Profile, services *connector.Services) {
	t.Helper()
	original := profile.Source()
	credential, err := profile.Status(ctx, profile.Directory())
	if err != nil {
		t.Fatal(err)
	}
	response := gatewayupgrade.Run(t, ctx, f, profile, services, "", true)
	u := response.Upgrade
	if u.Phase != "complete" || !u.ServiceRestarted || !u.DeviceIdentityPreserved || u.Supervisor != (nativeupgrade.NativeTransition{}) || !u.Native.RootContextMatches || !u.Native.CapabilitiesVerified {
		t.Fatalf("uninitialized installation did not complete without an operation: %+v", u)
	}
	assertGatewayUninitializedProfile(t, profile, original)
	if response.Credential == nil || *response.Credential != credential {
		t.Fatal("uninitialized upgrade changed the saved device identity")
	}
	services.AssertHandoff(t, original.DelegateExecutable, profile.Selected())
	assertGatewayUninitializedPublicStatus(t, ctx, f)
}

func assertGatewayUninitializedProfile(t *testing.T, profile *nativeprofile.Profile, original deviceclient.LocalContextInfo) {
	t.Helper()
	if !profile.Migrated() || !profile.Updated() || profile.Source().DelegateRoot != original.DelegateRoot || profile.Source().DelegateRootContext != original.DelegateRootContext || profile.Source().DelegateExecutable != profile.Selected() || !slices.Equal(profile.Source().WorkspaceIDs, original.WorkspaceIDs) {
		t.Fatal("uninitialized upgrade changed the original root/profile selection")
	}
}

func assertGatewayUninitializedPublicStatus(t *testing.T, ctx context.Context, f *nativecli.Fixture) {
	t.Helper()
	status, code, err := f.Command(ctx, "status")
	if err != nil || code != 0 || status.RootID != f.RootID() || status.SupervisorControl == nil || status.SupervisorControl.State != "not_initialized" || status.SupervisorControl.NextAction != "none" {
		t.Fatalf("passive final Native status lost bootstrap-on-dispatch: exit=%d root_matches=%t control=%+v err=%v", code, status.RootID == f.RootID(), status.SupervisorControl, err)
	}
}

func assertGatewayCurrentInfrastructureAbsent(t *testing.T, ctx context.Context, f *nativecli.Fixture) {
	t.Helper()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, f.Root(), predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	_, observeErr := reader.InfrastructureRecordNamesContext(ctx)
	closeErr := reader.Close()
	causeassert.Require(t, "uninitialized Native owner journal", observeErr, os.ErrNotExist)
	if closeErr != nil {
		t.Fatalf("uninitialized upgrade provisioned a Native owner journal: observation=%v close=%v", observeErr, closeErr)
	}
}

func requireGatewayCurrentPrivateFault(t *testing.T, bind gatewayupgrade.Bind, ctx context.Context, f *nativecli.Fixture, token, kind string) {
	t.Helper()
	if kind == "malformed_journal" {
		store, err := taskdir.OpenExistingStoreMetadataContext(ctx, f.Root(), predicate.Default())
		if err != nil {
			t.Fatal(err)
		}
		pin, pinErr := store.PinRootContext(ctx)
		_, _, observeErr := upgradeview.Observe(ctx, pin, "")
		closeErr := store.Close()
		var syntax *json.SyntaxError
		causeassert.Require(t, "malformed journal", observeErr, queueprotocol.ErrBinding)
		if pinErr != nil || closeErr != nil || !errors.As(observeErr, &syntax) {
			t.Fatalf("malformed journal lost its canonical raw decode fault: pin=%v close=%v observation=%v", pinErr, closeErr, observeErr)
		}
		return
	}
	maintenance := bind(ctx, app.Dependencies{Environment: f.Environment()})
	observed, err := maintenance.Ensure(ctx, nativeupgrade.NativeMaintenanceRequest{Root: f.Root(), ExpectedRoot: token})
	causeassert.Require(t, "non-directory private state", err, queueprotocol.ErrBinding)
	if observed != (nativeupgrade.NativeTransition{}) {
		t.Fatalf("non-directory private state was treated as absence or lost its raw fault: observed=%+v err=%v", observed, err)
	}
}

func runGatewayCurrentAdmissionRefusal(t *testing.T, ctx context.Context, f *nativecli.Fixture, profile *nativeprofile.Profile, services *connector.Services) {
	t.Helper()
	dependencies := app.Dependencies{
		Gateway:     &gatewayoptions.Dependencies{Client: profile, Executable: profile.Selected(), Services: services, Environment: f.Environment()},
		Environment: f.Environment(), RunnerExecutable: filepath.Join(f.Bin(), "delegate-run"), InitialSupervisorExecutable: f.Client(),
	}
	gui := launcher.New(t, ctx, f.Base(), dependencies, profile)
	dependencies.Gateway.GUIUpgrade = gui.Control()
	var output, diagnostic bytes.Buffer
	code := app.RunContext(ctx, []string{"gateway", "upgrade", "--root", f.Root(), "--profile", profile.Directory(), "--accept-execution-policy-removal", "--json"}, &output, &diagnostic, dependencies)
	gui.ObserveFinishedInvocation()
	var response gatewayreply.Response
	if err := json.Unmarshal(output.Bytes(), &response); err != nil || code != 1 || response.Upgrade == nil || response.Failure == "" || response.Upgrade.Supervisor != (nativeupgrade.NativeTransition{}) {
		t.Fatalf("invalid private state did not remain a hard public failure: exit=%d failure=%s decode_error=%t", code, response.Failure, err != nil)
	}
}
