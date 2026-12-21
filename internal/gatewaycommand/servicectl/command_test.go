package servicectl_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/commandfixture"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/sdkfixture"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/servicefixture"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/servicectl"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"

	"github.com/hishamkaram/delegation-layer/internal/config"
	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
)

func TestGatewayGUIServiceFailureRequestsSessionCheck(t *testing.T) {
	failure, next, code, matched := servicectl.PublicError(servicefault.ErrGUIRequired)
	if !matched || failure != "gateway_gui_session_required" || next != "check_user_gui_session" || code != 1 {
		t.Fatalf("GUI availability error retained a caller-context requirement: %s %s %d %t", failure, next, code, matched)
	}
}

func TestGatewayConnectInstallsStartsAndRetainsEnrollmentOnManagerFailure(t *testing.T) {
	for _, failInstall := range []bool{false, true} {
		t.Run(map[bool]string{false: "registered", true: "manager-unavailable"}[failInstall], func(t *testing.T) {
			client := &sdkfixture.Client{}
			service := &servicefixture.Manager{}
			if failInstall {
				service.InstallErr = servicefault.ErrManager
			}
			deps := commandfixture.Dependencies(t, client)
			deps.Services = servicefixture.Factory{Service: service}
			a := input.Arguments{Action: "connect", GatewayURL: "https://gateway.example", Headless: true, DeviceName: "test-device"}
			var output, diagnostic bytes.Buffer
			code := gatewaycommand.Run(testcontext.Bounded(t), a, filepath.Join(t.TempDir(), "state"), true, &output, &diagnostic, deps)
			wantCalls, wantCode := []string{"install", "start"}, 0
			if failInstall {
				wantCalls, wantCode = []string{"install"}, 1
			}
			if code != wantCode || client.ConnectCalls != 1 || !reflect.DeepEqual(service.Calls, wantCalls) {
				t.Fatalf("unexpected connector startup: exit%d enrolled%d manager%v", code, client.ConnectCalls, service.Calls)
			}
			if !bytes.Contains(output.Bytes(), []byte(`"credential_state":"valid"`)) || !bytes.Contains(output.Bytes(), []byte(`"online":"unknown"`)) {
				t.Fatalf("enrollment lost or manager registration treated as connectivity: %s", output.Bytes())
			}
			if failInstall && !bytes.Contains(output.Bytes(), []byte(`"failure":"gateway_service_manager_failed"`)) {
				t.Fatalf("manager prerequisite failure lost its actionable code: %s", output.Bytes())
			}
		})
	}
}

func TestGatewayCleanupUsesCurrentHelperAndKeepsMissingSavedSource(t *testing.T) {
	root, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	profile := filepath.Join(root, "profile")
	if err = os.Mkdir(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	// Metadata-only fixture. Correct source validation rejects before execution.
	if err = os.WriteFile(filepath.Join(root, "systemctl"), []byte("manager fixture; never executed\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	deps := commandfixture.Dependencies(t, &sdkfixture.Client{})
	deps.Environment = []string{"PATH=" + root}

	manager, err := deps.ServiceSelection(profile).Native(filepath.Join(root, "removed-delegate"))
	if err != nil {
		t.Fatalf("missing saved executable blocked cleanup manager: %v", err)
	}
	if _, err = manager.Install(testcontext.Bounded(t)); !errors.Is(err, servicedef.ErrConfiguration) {
		t.Fatalf("cleanup helper silently replaced saved service source: %v", err)
	}
}
