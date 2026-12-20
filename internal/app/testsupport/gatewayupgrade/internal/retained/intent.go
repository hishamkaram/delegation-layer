package retained

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/connector"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/launcher"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/nativeprofile"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradedriver"
	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"
	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// Only retained invocation intent is historical DATA. The real Manager
// publishes/claims/finishes its request; the child constructs the actual App
// Native maintenance owner. This does not prove how an earlier receipt arose.
type gatewayRetainedInspectionControl struct {
	gatewayservice.GUIUpgradeControl
	operation string
}

func (c gatewayRetainedInspectionControl) RunGUIUpgrade(ctx context.Context, request guiupgrade.Request) (guiupgrade.Result, error) {
	if request.ExpectedOperation != "" && request.ExpectedOperation != c.operation {
		return guiupgrade.Result{}, task.ErrRequestConflict
	}
	request.ExpectedOperation = c.operation
	return c.GUIUpgradeControl.RunGUIUpgrade(ctx, request)
}

func Run(t *testing.T, ctx context.Context, f *nativecli.Fixture, profile *nativeprofile.Profile, services *connector.Services, operation string) gatewayreply.Response {
	t.Helper()
	deps := app.Dependencies{Gateway: &gatewayoptions.Dependencies{Client: profile, Executable: profile.Selected(), Services: services, Environment: f.Environment()}, Environment: f.Environment(), RunnerExecutable: filepath.Join(f.Bin(), "delegate-run"), InitialSupervisorExecutable: f.Client()}
	gui := launcher.New(t, ctx, f.Base(), deps, profile)
	deps.Gateway.GUIUpgrade = gatewayRetainedInspectionControl{GUIUpgradeControl: gui.Control(), operation: operation}
	args := []string{"gateway", "upgrade", "--root", f.Root(), "--profile", profile.Directory(), "--accept-execution-policy-removal", "--json"}
	ticks := time.NewTicker(upgradedriver.PollCadence)
	defer ticks.Stop()
	for {
		var output, diagnostic bytes.Buffer
		code := app.RunContext(ctx, args, &output, &diagnostic, deps)
		gui.ObserveFinishedInvocation()
		var reply gatewayreply.Response
		if err := json.Unmarshal(output.Bytes(), &reply); err != nil || reply.Upgrade == nil {
			t.Fatalf("retained-A public result unavailable: exit=%d err=%v", code, err)
		}
		if code == 0 {
			gui.AssertCompleted(t, ctx, args, deps, reply, operation)
			return reply
		}
		if code != 3 || reply.Failure != "gateway_upgrade_pending" || reply.NextAction != "retry_gateway_upgrade_same_profile" || reply.Upgrade.Supervisor.OperationID != operation {
			t.Fatalf("retained-A public upgrade failed: exit=%d reply=%+v", code, reply)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticks.C:
		}
	}
}
