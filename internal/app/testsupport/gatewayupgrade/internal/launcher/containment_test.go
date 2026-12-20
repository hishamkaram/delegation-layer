package launcher

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/connector"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/nativeprofile"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"
	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

func TestGatewayGUIUpgradeRejectsCapturedContainedCallerBeforeQuiesce(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	token, err := store.RootTokenContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(store.Root, "gateway")
	if err = os.Mkdir(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	executable, err := verifiedexec.LocatePath("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	client := nativeprofile.FromSource(profile, executable, deviceclient.LocalContextInfo{DelegateExecutable: executable, DelegateRoot: store.Root, DelegateRootContext: token})
	services := connector.New(profile)
	t.Setenv("DELEGATION_LAYER_PROCESS_SCOPE", "pg:"+strings.Repeat("d", 32))
	deps := app.Dependencies{Gateway: &gatewayoptions.Dependencies{Client: client, Executable: executable, Services: services, NativeInstallation: guiUpgradeReadyNative{}}}
	var output, diagnostic bytes.Buffer
	code := app.RunContext(ctx, []string{"gateway", "upgrade", "--root", store.Root, "--profile", profile, "--accept-execution-policy-removal", "--json"}, &output, &diagnostic, deps)
	if services.Called() || client.Migrated() || client.Updated() {
		t.Fatalf("contained original invocation quiesced or committed before validation: service_calls=%v migrated=%t updated=%t", services.Calls(), client.Migrated(), client.Updated())
	}
	if code == 0 {
		t.Fatal("contained original invocation was accepted")
	}
}

type guiUpgradeReadyNative struct{}

func (guiUpgradeReadyNative) Inspect(context.Context, string, string) (nativeupgrade.NativeTransition, error) {
	return nativeupgrade.NativeTransition{}, nil
}

func (guiUpgradeReadyNative) Ensure(context.Context, string, string, nativeupgrade.NativeTransition) (nativeupgrade.NativeTransition, error) {
	return nativeupgrade.NativeTransition{}, nil
}

func (guiUpgradeReadyNative) Verify(context.Context, string, string) error { return nil }

func (guiUpgradeReadyNative) VerifyReady(context.Context, string, string) error { return nil }
