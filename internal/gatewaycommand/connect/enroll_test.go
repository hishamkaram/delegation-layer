package connect_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/commandfixture"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/sdkfixture"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"
)

func TestGatewayConnectPinsNativeSourceWithoutApprovingWorkspaces(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	client := &sdkfixture.Client{}
	a := input.Arguments{Action: "connect", GatewayURL: "https://gateway.example", Headless: true, DeviceName: "test-device"}
	var output, diagnostic bytes.Buffer
	if code := gatewaycommand.Run(testcontext.Bounded(t), a, root, true, &output, &diagnostic, commandfixture.Dependencies(t, client)); code != 0 {
		t.Fatalf("connect exit=%d output=%s diagnostic=%s", code, output.String(), diagnostic.String())
	}
	if client.ConnectCalls != 1 || client.Options.DelegateRootContext == "" || client.Options.DelegateRoot == "" || client.Options.ProfileDirectory != filepath.Join(client.Options.DelegateRoot, "gateway") || client.Options.Workspaces != nil {
		t.Fatalf("invalid pinned connect source: calls=%d options=%s", client.ConnectCalls, client.Options.String())
	}
	var response gatewayreply.Response
	if err := json.Unmarshal(output.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Online != "unknown" || response.ExecutionReadiness != "unknown" {
		t.Fatalf("credential was treated as live readiness: %+v", response)
	}
	if bytes.Contains(output.Bytes(), []byte(client.Options.DelegateRootContext)) {
		t.Fatal("raw Native root token exposed in CLI response")
	}
}

func TestGatewayDeviceFlowBrowserFailureAndHeadlessKeepOneChallenge(t *testing.T) {
	for _, headless := range []bool{false, true} {
		t.Run(map[bool]string{false: "browser-unavailable", true: "headless"}[headless], func(t *testing.T) { testGatewayDeviceFlowChallenge(t, headless) })
	}
}

func testGatewayDeviceFlowChallenge(t *testing.T, headless bool) {
	t.Helper()
	client := &sdkfixture.Client{Challenge: true}
	deps := commandfixture.Dependencies(t, client)
	opened := 0
	deps.OpenBrowser = func(ctx context.Context, uri string) error {
		opened++
		if uri != "https://issuer.example/activate" {
			t.Fatalf("secret or unverified URI passed to opener: %q", uri)
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("browser activation is unbounded")
		}
		return errors.New("activation unavailable")
	}
	a := input.Arguments{Action: "connect", GatewayURL: "https://gateway.example", Headless: headless, DeviceName: "test-device"}
	var output, diagnostic bytes.Buffer
	if code := gatewaycommand.Run(testcontext.Bounded(t), a, filepath.Join(t.TempDir(), "state"), true, &output, &diagnostic, deps); code != 0 {
		t.Fatalf("flow exit=%d output=%s", code, output.String())
	}
	if client.ConnectCalls != 1 || strings.Count(diagnostic.String(), "User code: USER-CODE") != 1 {
		t.Fatalf("flow or challenge repeated: calls%d diagnostic%s", client.ConnectCalls, diagnostic.String())
	}
	if (headless && opened != 0) || (!headless && opened != 1) {
		t.Fatalf("headless=%t opener calls%d", headless, opened)
	}
	if bytes.Contains(output.Bytes(), []byte("USER-CODE")) || strings.Contains(diagnostic.String(), "PRIVATE-COMPLETE") {
		t.Fatal("auth secrets escaped intentional challenge display")
	}
}

func TestGatewayUnattendedStdinUsesSameSDKSource(t *testing.T) {
	client := &sdkfixture.Client{}
	deps := commandfixture.Dependencies(t, client)
	stdin := bytes.NewBufferString("owned test token source")
	deps.Input = stdin
	a := input.Arguments{Action: "connect", GatewayURL: "https://gateway.example", TokenFile: "-", Headless: true, DeviceName: "test-device"}
	if code := gatewaycommand.Run(testcontext.Bounded(t), a, filepath.Join(t.TempDir(), "state"), true, io.Discard, io.Discard, deps); code != 0 {
		t.Fatalf("unattended exit%d", code)
	}
	if client.Options.EnrollmentTokenFile != "" || client.Options.EnrollmentTokenReader != stdin || stdin.Len() == 0 {
		t.Fatal("Native wrapper consumed/replaced the SDK token reader")
	}
}
