package gatewayupgrade

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/connector"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/launcher"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/nativeprofile"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradedriver"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"
	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"
	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func ReadRoot(t *testing.T, f *nativecli.Fixture) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.Root(), "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func Run(t *testing.T, ctx context.Context, f *nativecli.Fixture, profile *nativeprofile.Profile, services *connector.Services, operation string, guiRouted bool) gatewayreply.Response {
	t.Helper()
	dependencies := app.Dependencies{
		Gateway: &gatewayoptions.Dependencies{
			Client: profile, Executable: profile.Selected(), Services: services, Environment: f.Environment(),
		},
		Environment: f.Environment(), RunnerExecutable: filepath.Join(f.Bin(), "delegate-run"), InitialSupervisorExecutable: f.Client(),
	}
	var gui *launcher.Fixture
	if guiRouted {
		gui = launcher.New(t, ctx, f.Base(), dependencies, profile)
		dependencies.Gateway.GUIUpgrade = gui.Control()
	}
	arguments := []string{"gateway", "upgrade", "--root", f.Root(), "--profile", profile.Directory(), "--accept-execution-policy-removal", "--json"}
	for range 4 {
		var output, diagnostic bytes.Buffer
		code := app.RunContext(ctx, arguments, &output, &diagnostic, dependencies)
		if gui != nil {
			gui.ObserveFinishedInvocation()
		}
		var response gatewayreply.Response
		if err := json.Unmarshal(output.Bytes(), &response); err != nil || response.Upgrade == nil {
			t.Fatalf("Gateway composition response unavailable: exit=%d err=%v", code, err)
		}
		if bytes.Contains(output.Bytes(), []byte(profile.Source().DelegateRootContext)) {
			t.Fatal("Gateway response exposed the opaque Native root token")
		}
		if code == 0 {
			if gui != nil {
				gui.AssertCompleted(t, ctx, arguments, dependencies, response, operation)
			}
			return response
		}
		if !gatewayUpgradeNativePending(response, code, operation) {
			t.Fatalf("actual App Gateway upgrade failed: exit=%d phase=%s failure=%s next=%s observed_operation=%s expected_operation=%s", code, response.Upgrade.Phase, response.Failure, response.NextAction, response.Upgrade.Supervisor.OperationID, operation)
		}
		if profile.Migrated() || profile.Updated() {
			t.Fatal("pending Native operation committed profile migration or source handoff")
		}
	}
	t.Fatal("same Gateway upgrade remained pending within its finite public workflow")
	return gatewayreply.Response{}
}

func gatewayUpgradeNativePending(response gatewayreply.Response, code int, operation string) bool {
	if code != 3 || response.Failure != "gateway_upgrade_pending" || response.NextAction != "retry_gateway_upgrade_same_profile" {
		return false
	}
	progress := response.Upgrade
	if progress == nil || progress.ServiceRestarted || progress.Native.RootContextMatches || progress.Native.CapabilitiesVerified {
		return false
	}
	// Only a fresh invocation may repeat maintenance without a bound operation.
	if operation == "" {
		return progress.Phase == "supervisor_maintenance_pending" && progress.Supervisor == (nativeupgrade.NativeTransition{})
	}
	transition := progress.Supervisor
	return progress.Phase == "supervisor_transition" && transition.Pending && transition.OperationID == operation && transition.Validate() == nil
}

func AssertCompletion(t *testing.T, ctx context.Context, f *nativecli.Fixture, profile *nativeprofile.Profile, services *connector.Services, response gatewayreply.Response, operation string) {
	t.Helper()
	u := response.Upgrade
	if u.Phase != "complete" || !u.ServiceRestarted || !u.DeviceIdentityPreserved || u.Supervisor.Pending || u.Supervisor.OperationID != operation {
		t.Fatalf("Gateway did not complete the exact Native operation: phase=%s operation=%s pending=%t", u.Phase, u.Supervisor.OperationID, u.Supervisor.Pending)
	}
	if response.Online != "unknown" || response.ExecutionReadiness != "unknown" || !profile.Migrated() || !profile.Updated() {
		t.Fatal("Gateway lost committed source state or invented live execution readiness")
	}
	RequireJournal(t, ctx, f, operation)
	services.AssertHandoff(t, profile.OriginalExecutable(), profile.Selected())
}

func RequireJournal(t *testing.T, ctx context.Context, f *nativecli.Fixture, operation string) {
	t.Helper()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, f.Root(), predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	pin, pinErr := reader.PinRootContext(ctx)
	if pinErr != nil {
		t.Fatal(errors.Join(pinErr, reader.Close()))
	}
	observed, found, observeErr := upgradeview.Observe(ctx, pin, upgradestate.UpgradeOperationID(operation))
	if err = errors.Join(observeErr, reader.Close()); err != nil || !found || !observed.Completed || string(observed.OperationID) != operation {
		t.Fatalf("canonical Native journal did not retain exact completion: found=%t err=%v", found, err)
	}
}

func Close(parent context.Context, t *testing.T, f *nativecli.Fixture, operation string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), hanglimit.Duration)
	defer cancel()
	completed := upgradedriver.Step(t, ctx, f.Root(), f.RootID(), f.Command, operation, infraupgrade.UpgradeMigrating, "ensure-owner", "--complete-upgrade", operation)
	if !completed.Completed {
		t.Error("cleanup retained an uncompleted exact Native operation")
		return
	}
	// Remember any replacement before the existing fixture joins every owner.
	f.Preflight(t, ctx)
}
