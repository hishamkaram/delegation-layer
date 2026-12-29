package foreground_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/commandfixture"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/sdkfixture"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/servicefixture"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/foreground"
	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/rootcontext"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/sdk"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/profilelock"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
)

type commandRuntime struct {
	profile  string
	serveErr error
	closeErr error
	closed   bool
	served   bool
}

func (r *commandRuntime) Serve(ctx context.Context) error {
	r.served = true
	if _, deadline := ctx.Deadline(); deadline {
		return errors.New("foreground runtime inherited login deadline")
	}
	probe, cancel := context.WithTimeout(ctx, hanglimit.Duration)
	defer cancel()
	if err := profilelock.WithProfileLock(probe, r.profile, func() error { return nil }); err != nil {
		return err
	}
	return r.serveErr
}

func (r *commandRuntime) Close() error { r.closed = true; return r.closeErr }

type runtimeClient struct {
	sdkfixture.Client
	runtime *commandRuntime
}

func (c *runtimeClient) OpenRuntime(context.Context, string) (sdk.Runtime, error) {
	return c.runtime, nil
}

func (c *runtimeClient) Connect(ctx context.Context, options deviceclient.ConnectOptions) (deviceclient.ConnectionStatus, error) {
	status, err := c.Client.Connect(ctx, options)
	if err == nil {
		err = os.Mkdir(options.ProfileDirectory, 0o700)
		c.runtime.profile = options.ProfileDirectory
	}
	return status, err
}

func TestGatewayConnectForegroundDoesNotInstallService(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	runtime := &commandRuntime{}
	client := &runtimeClient{runtime: runtime}
	service := &servicefixture.Manager{}
	deps := commandfixture.Dependencies(t, client)
	deps.Services = servicefixture.Factory{Service: service}
	a := input.Arguments{Action: "connect", GatewayURL: "https://gateway.example", Foreground: true, Headless: true, DeviceName: "test-device"}
	var output, diagnostic bytes.Buffer
	code := gatewaycommand.Run(ctx, a, filepath.Join(t.TempDir(), "state"), true, &output, &diagnostic, deps)
	if code != 0 || client.ConnectCalls != 1 || !runtime.served || !runtime.closed || len(service.Calls) != 0 {
		t.Fatalf("foreground ownership failed: exit%d enrolled%d served%t closed%t manager%v output%s", code, client.ConnectCalls, runtime.served, runtime.closed, service.Calls, output.Bytes())
	}
}

func TestGatewayForegroundReleasesStartupLockAndJoinsRuntime(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	root, observed, err := rootcontext.Inspect(testcontext.Bounded(t), filepath.Join(t.TempDir(), "state"), predicate.Default(), true)
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(root, "gateway")
	if err = os.Mkdir(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	serveFault, closeFault := errors.New("serve fault"), errors.New("close fault")
	runtime := &commandRuntime{profile: profile, serveErr: serveFault, closeErr: closeFault}
	client := &runtimeClient{runtime: runtime}
	deps := commandfixture.Dependencies(t, client)
	client.Local.DelegateRoot, client.Local.DelegateRootContext = root, observed.RootToken

	_, err = foreground.Serve(ctx, deps.Selected(profile), gatewayreply.Response{})
	if !runtime.served || !runtime.closed || !errors.Is(err, serveFault) || !errors.Is(err, closeFault) {
		t.Fatalf("runtime not joined outside startup lock: served%t closed%t err%v", runtime.served, runtime.closed, err)
	}
	runtime.serveErr, runtime.closeErr = context.Canceled, nil
	runtime.served, runtime.closed = false, false
	_, err = foreground.Serve(ctx, deps.Selected(profile), gatewayreply.Response{})
	if !runtime.served || !runtime.closed || !errors.Is(err, context.Canceled) {
		t.Fatalf("unqualified cancellation became successful shutdown: served%t closed%t err%v", runtime.served, runtime.closed, err)
	}
}
