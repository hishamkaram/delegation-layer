package output

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/managerstate"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
)

func TestGatewayHumanExplainsWithheldBusyCredentialFactsWithoutChangingJSON(t *testing.T) {
	// SDK Status returns this busy shape before reading identity metadata:
	// deviceclient/status.go:36-48 and ConnectionStatus's optional facts.
	for _, test := range []struct {
		name, state string
		busy, note  bool
	}{
		{"busy unknown", "unknown", true, true},
		{"not busy unknown", "unknown", false, false},
		{"busy other state", "valid", true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			credential := deviceclient.ConnectionStatus{GatewayID: "gateway", GatewayURL: "https://gateway.invalid", CredentialState: test.state, IdentityInUse: test.busy}
			response := gatewayreply.Response{SchemaVersion: 1, Command: "gateway", Action: "doctor", Credential: &credential, Online: "unknown", ExecutionReadiness: "unknown"}
			before, err := json.Marshal(response)
			if err != nil {
				t.Fatal(err)
			}
			var human, diagnostic bytes.Buffer
			if Present(response, nil, false, &human, &diagnostic) != 0 || diagnostic.Len() != 0 {
				t.Fatal("successful credential observation became failure")
			}
			const note = "Credential details were not observed because the identity is in use."
			if strings.Contains(human.String(), note) != test.note {
				t.Fatalf("wrong withheld-facts explanation: %s", human.String())
			}
			assertCredentialJSONAndWithheldFactsUnchanged(t, response, before)
		})
	}
}

func assertCredentialJSONAndWithheldFactsUnchanged(t *testing.T, response gatewayreply.Response, before []byte) {
	t.Helper()
	var output, diagnostic bytes.Buffer
	if Present(response, nil, true, &output, &diagnostic) != 0 {
		t.Fatal("JSON observation became failure")
	}
	if !bytes.Equal(bytes.TrimSpace(output.Bytes()), before) || strings.Contains(output.String(), "Credential details were not observed") {
		t.Fatal("human explanation changed JSON contract")
	}
	credential := response.Credential
	if credential.DeviceID != "" || credential.CredentialGeneration != 0 || !credential.CertificateExpiresAt.IsZero() {
		t.Fatal("presentation invented withheld credential facts")
	}
}

func TestGatewayFailureProjectionKeepsSDKKindAndRedactsCause(t *testing.T) {
	var output, diagnostic bytes.Buffer
	err := errors.Join(deviceclient.ErrDenied, errors.New("PRIVATE-FAILURE-CAUSE"))
	code := Present(gatewayreply.Response{Command: "gateway", Action: "connect"}, err, true, &output, &diagnostic)
	if code != 1 || !strings.Contains(output.String(), "gateway_connection_denied") || strings.Contains(output.String(), "PRIVATE-FAILURE-CAUSE") {
		t.Fatalf("failure projection: code%d output%s", code, output.String())
	}
}

func TestAProfileThatWasNeverConnectedIsToldToConnect(t *testing.T) {
	for _, asJSON := range []bool{false, true} {
		var output, diagnostic bytes.Buffer
		_, err := deviceclient.GetAccessPolicy(t.Context(), filepath.Join(t.TempDir(), "missing-profile"))
		code := Present(gatewayreply.Response{Command: "gateway", Action: "status"}, err, asJSON, &output, &diagnostic)
		answer := output.String() + diagnostic.String()
		if code != 1 || !strings.Contains(answer, "gateway_not_connected") || !strings.Contains(answer, "connect_gateway") || !asJSON && !strings.Contains(answer, "Run delegate gateway connect to enroll this device") {
			t.Fatalf("exit %d: %s", code, answer)
		}
	}
}

func TestGatewayServiceFailureProjectionKeepsDistinctRecoveryActions(t *testing.T) {
	for _, tc := range []struct {
		kind error
		code string
		next string
	}{
		{servicefault.ErrServiceChanged, "gateway_service_changed", "retry_same_profile"},
		{servicedef.ErrForeignService, "gateway_service_changed", "stop_and_report"},
		{servicefault.ErrManagerCacheStale, "gateway_service_cache_stale", "retry_service_stop"},
	} {
		t.Run(tc.next, func(t *testing.T) {
			var output, diagnostic bytes.Buffer
			err := errors.Join(tc.kind, errors.New("PRIVATE-SERVICE-CAUSE"))
			code := Present(gatewayreply.Response{Command: "gateway", Action: "disconnect"}, err, true, &output, &diagnostic)
			if code != 1 || !strings.Contains(output.String(), `"failure":"`+tc.code+`"`) || !strings.Contains(output.String(), `"next_action":"`+tc.next+`"`) || strings.Contains(output.String(), "PRIVATE-SERVICE-CAUSE") {
				t.Fatalf("service change projection: code%d output%s", code, output.String())
			}
		})
	}
}

func TestGatewayOversizedOutputEmitsNoPartialAuthority(t *testing.T) {
	var output bytes.Buffer
	if err := WriteJSON(&output, gatewayreply.Response{Profile: strings.Repeat("x", controlrecord.MaxControlRecordSize)}); err == nil || output.Len() != 0 {
		t.Fatalf("oversized response emitted partial data: length%d err%v", output.Len(), err)
	}
}

type shortGatewayWriter struct{}

func (shortGatewayWriter) Write(data []byte) (int, error) { return len(data) - 1, nil }

func TestGatewayOutputReportsShortWrites(t *testing.T) {
	if err := WriteJSON(shortGatewayWriter{}, gatewayreply.Response{Command: "gateway"}); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short output accepted: %v", err)
	}
}

func workspaceHumanResponse() gatewayreply.Response {
	workspaces := []deviceclient.Workspace{
		{Alias: "alpha", ID: "a", Revision: 2, Enabled: true, Directory: "/alpha"},
		{Alias: "beta", ID: "b", Revision: 3, Directory: "/beta"},
	}
	return gatewayreply.Response{
		Action: "workspaces", Profile: "profile", Online: "offline", ExecutionReadiness: "not_checked",
		Access: &deviceclient.AccessPolicy{Mode: deviceclient.AccessWorkspaces, Revision: 4}, Workspaces: &workspaces,
		Workspace: &deviceclient.Workspace{Alias: "selected", ID: "s", Revision: 5, Enabled: true, Directory: "/selected"},
		Service:   &managerstate.Status{Name: "connector", Installed: true, State: "ready"},
	}
}

const (
	workspaceHumanPrefix = "gateway workspaces: profile=profile online=offline execution_readiness=not_checked\nfilesystem_access=workspaces revision=4\n"
	workspaceHumanRows   = "workspace=alpha id=a revision=2 enabled=true directory=/alpha\nworkspace=beta id=b revision=3 enabled=false directory=/beta\n"
)

func TestGatewayHumanWorkspaceOutputPreservesLiteralOrder(t *testing.T) {
	var output bytes.Buffer
	if err := WriteHuman(&output, workspaceHumanResponse()); err != nil {
		t.Fatal(err)
	}
	const wanted = workspaceHumanPrefix + workspaceHumanRows + "workspace=selected id=s revision=5 enabled=true directory=/selected\nservice=connector installed=true state=ready stop_requested=false\n"
	if output.String() != wanted {
		t.Fatalf("human output changed: got %q; wanted %q", output.String(), wanted)
	}
}

type failingWorkspaceHumanWriter struct {
	bytes.Buffer
	remaining, failures int
	cause               error
}

func (w *failingWorkspaceHumanWriter) Write(data []byte) (int, error) {
	if w.remaining == 0 {
		w.failures++
		return 0, w.cause
	}
	w.remaining--
	return w.Buffer.Write(data)
}

func TestGatewayHumanWorkspaceWriteFailureStopsBeforeLaterOutput(t *testing.T) {
	cause := errors.New("workspace output refused")
	for _, test := range []struct {
		name, prefix string
		before       int
	}{
		{"list", workspaceHumanPrefix, 2},
		{"selected", workspaceHumanPrefix + workspaceHumanRows, 4},
	} {
		t.Run(test.name, func(t *testing.T) {
			output := &failingWorkspaceHumanWriter{remaining: test.before, cause: cause}
			if err := WriteHuman(output, workspaceHumanResponse()); !errors.Is(err, cause) || output.String() != test.prefix || output.failures != 1 {
				t.Fatalf("workspace failure changed output/order: err=%v output=%q failed_writes=%d", err, output.String(), output.failures)
			}
		})
	}
}
