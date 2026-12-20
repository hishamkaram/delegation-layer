package launcher

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/connector"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/nativeprofile"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"
	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"
	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice"
	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

type gatewayGUIClaimCounter struct {
	*gatewayservice.Manager
	calls atomic.Int32
}

func (c *gatewayGUIClaimCounter) ClaimGUIUpgrade(ctx context.Context, request guiupgrade.Request) (*gatewayservice.GUIUpgradeClaim, error) {
	c.calls.Add(1)
	return c.Manager.ClaimGUIUpgrade(ctx, request)
}

type gatewayGUIUnexpectedNative struct{ calls atomic.Int32 }

func (n *gatewayGUIUnexpectedNative) Verify(context.Context, string, string) error {
	n.calls.Add(1)
	return task.ErrRequestConflict
}

func (n *gatewayGUIUnexpectedNative) VerifyReady(context.Context, string, string) error {
	n.calls.Add(1)
	return task.ErrRequestConflict
}

func (n *gatewayGUIUnexpectedNative) Inspect(context.Context, string, string) (nativeupgrade.NativeTransition, error) {
	n.calls.Add(1)
	return nativeupgrade.NativeTransition{}, task.ErrRequestConflict
}

func (n *gatewayGUIUnexpectedNative) Ensure(context.Context, string, string, nativeupgrade.NativeTransition) (nativeupgrade.NativeTransition, error) {
	n.calls.Add(1)
	return nativeupgrade.NativeTransition{}, task.ErrRequestConflict
}

func TestGatewayUpgradeGUIChildRefusesOtherProfileControl(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	executable, err := verifiedexec.LocatePath("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	profile := nativeprofile.New(t, ctx, store.Root, base, base)
	profile.SelectExecutable(executable)
	services := connector.New(profile.Directory())
	native := &gatewayGUIUnexpectedNative{}
	dependencies := app.Dependencies{Gateway: &gatewayoptions.Dependencies{
		Client: profile, Services: services, Executable: executable, NativeInstallation: native, Environment: []string{"PATH=/usr/bin:/bin"},
	}}
	gui := New(t, ctx, base, dependencies, profile)
	dependencies.Gateway.GUIUpgrade = gui.manager
	if err = os.Mkdir(filepath.Join(base, "other-profile"), 0o700); err != nil {
		t.Fatal(err)
	}
	other, err := gatewayservice.New(gatewayservice.Config{
		Platform: servicedef.MacOS, ProfileDirectory: filepath.Join(base, "other-profile"), Executable: executable,
		Directory: filepath.Join(base, "other-units"), ManagerExecutable: executable, UID: os.Getuid(), Path: "/usr/bin:/bin", Runner: gui,
		RuntimeInactive: func(context.Context) (bool, error) { return true, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	control := &gatewayGUIClaimCounter{Manager: other}
	gui.childControl = control
	var output, diagnostic bytes.Buffer
	code := app.RunContext(ctx, []string{"gateway", "upgrade", "--root", store.Root, "--profile", profile.Directory(), "--accept-execution-policy-removal", "--json"}, &output, &diagnostic, dependencies)
	var response gatewayreply.Response
	if err = json.Unmarshal(output.Bytes(), &response); err != nil || code != 3 || response.Failure != "gateway_upgrade_not_started" {
		t.Fatalf("other-profile claim did not fail closed: code=%d failure=%s err=%v", code, response.Failure, err)
	}
	if control.calls.Load() != 1 || native.calls.Load() != 0 || services.Called() || profile.Migrated() || profile.Updated() {
		t.Fatal("child ignored injected claim scope or reached Native/SDK/service mutation")
	}
}
