package probe

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	connretry "github.com/hishamkaram/delegation-layer/internal/remote/connection"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/sshconfig"
	"github.com/hishamkaram/delegation-layer/internal/sshtransport"
)

func probeFixtureResponse() remoteprotocol.Response {
	return remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: remoteprotocol.Identity{Host: "worker", User: "remote", HostKey: "SHA256:fixture", Port: 22, Root: "/state", RootID: strings.Repeat("a", 32)}}
}

func requireProbeStage(t *testing.T, stages []Stage, name, state, code string) Stage {
	t.Helper()
	for _, stage := range stages {
		if stage.Stage != name {
			continue
		}
		if stage.State != state || stage.Code != code {
			t.Fatalf("%s = %#v, want state=%s code=%s", name, stage, state, code)
		}
		return stage
	}
	t.Fatalf("missing stage %s", name)
	return Stage{}
}

func TestProbeStagesDoNotInventSuccessWithoutResponse(t *testing.T) {
	for _, response := range []*remoteprotocol.Response{nil, {}, {Version: remoteprotocol.ProtocolVersion}, {Version: remoteprotocol.ProtocolVersion, Identity: remoteprotocol.Identity{Root: "/state", RootID: strings.Repeat("a", 32)}}} {
		stages := Stages(response, nil, "claude:print", "/project")
		for _, stage := range stages {
			if stage.State != "unknown" {
				t.Fatalf("invented success without verified endpoint: %#v", stage)
			}
		}
	}
}

func TestProbeConfigurationSourceIsTypedAndRedacted(t *testing.T) {
	for _, test := range []struct{ code, directive string }{
		{"unsupported_ssh_directive", "proxyjump"},
		{"unsupported_ssh_algorithm_policy", "ciphers"},
		{"ssh_algorithm_policy_unrepresentable", "kexalgorithms"},
	} {
		t.Run(test.code, func(t *testing.T) {
			const file = "/home/user/.ssh/config"
			cause := errors.Join(&sshconfig.Error{Code: test.code, File: file, Line: 7, Directive: test.directive}, errors.New("SECRET_USER_VALUE"))
			stages := Stages(nil, cause, "claude:print", "/project")
			stage := requireProbeStage(t, stages, "config", "failed", test.code)
			if stage.File != file || stage.Line != 7 || stage.Directive != test.directive || stage.NextAction == "" {
				t.Fatalf("lost actionable source: %#v", stage)
			}
			requireProbeStage(t, stages, "connectivity", "skipped", "earlier_stage_failed")
			data, err := json.Marshal(stages)
			if err != nil || strings.Contains(string(data), "SECRET_USER_VALUE") {
				t.Fatalf("cause value exposed: %s %v", data, err)
			}
		})
	}
}

func TestProbeTransportStageFailures(t *testing.T) {
	for _, test := range []struct{ code, stage, connectivity, trust string }{
		{"unreachable", "connectivity", "failed", "skipped"},
		{"host_key_unknown", "trust", "succeeded", "failed"},
		{"host_key_changed", "trust", "succeeded", "failed"},
		{"agent_unavailable", "authentication", "unknown", "unknown"},
		{"auth_key_needs_agent", "authentication", "unknown", "unknown"},
		{"authentication_unavailable", "authentication", "unknown", "unknown"},
		{"authentication_failed", "authentication", "succeeded", "succeeded"},
		{"ssh_algorithm_negotiation_failed", "endpoint", "succeeded", "unknown"},
		{"remote_delegate_missing", "endpoint", "succeeded", "succeeded"},
		{"remote_delegate_not_executable", "endpoint", "succeeded", "succeeded"},
		{"remote_endpoint_failed", "endpoint", "succeeded", "succeeded"},
	} {
		t.Run(test.code, func(t *testing.T) {
			stages := Stages(nil, &sshtransport.Error{Code: test.code}, "claude:print", "/project")
			requireProbeStage(t, stages, test.stage, "failed", test.code)
			for _, stage := range stages {
				if stage.Stage == "connectivity" && stage.State != test.connectivity {
					t.Fatalf("connectivity overclaim: %#v", stage)
				}
				if stage.Stage == "trust" && stage.State != test.trust {
					t.Fatalf("trust overclaim: %#v", stage)
				}
			}
			requireProbeStage(t, stages, "provider_preparation", "skipped", "earlier_stage_failed")
		})
	}
}

func TestProbeAuthenticationExplainsOnlySelectedUnsupportedGSSAPI(t *testing.T) {
	for _, code := range []string{"authentication_unavailable", "authentication_failed", "agent_unavailable"} {
		for _, unavailable := range []bool{false, true} {
			cause := fmt.Errorf("SECRET_AUTH_DATA: %w", &sshtransport.Error{Code: code, GSSAPIUnavailable: unavailable})
			stages := Stages(nil, cause, "claude:print", "/project")
			stage := requireProbeStage(t, stages, "authentication", "failed", code)
			if strings.Contains(stage.NextAction, "GSSAPI/Kerberos") != unavailable {
				t.Fatalf("incorrect authentication guidance: %+v", stage)
			}
			data, err := json.Marshal(stages)
			if err != nil || strings.Contains(string(data), "SECRET_AUTH_DATA") {
				t.Fatalf("authentication data exposed: %s %v", data, err)
			}
		}
	}
}

func TestProbeRemoteFailureKeepsVerifiedEarlierStages(t *testing.T) {
	for _, test := range []struct{ code, stage string }{{"root_unavailable", "root"}, {"root_identity_changed", "root"}, {"resident_not_ready", "resident"}} {
		t.Run(test.code, func(t *testing.T) {
			response := probeFixtureResponse()
			response.Failure = &remoteprotocol.Failure{Code: test.code, Message: "SECRET_REMOTE_VALUE"}
			stages := Stages(&response, &connretry.OperationError{Code: test.code, Message: "SECRET_REMOTE_VALUE"}, "claude:print", "/project")
			requireProbeStage(t, stages, "endpoint", "succeeded", "")
			requireProbeStage(t, stages, test.stage, "failed", test.code)
			requireProbeStage(t, stages, "provider_preparation", "skipped", "earlier_stage_failed")
			data, err := json.Marshal(stages)
			if err != nil || strings.Contains(string(data), "SECRET_REMOTE_VALUE") {
				t.Fatalf("remote value exposed: %s %v", data, err)
			}
		})
	}
}

func TestProbeProviderPreparationNeedsDiscriminatedStaticEvidence(t *testing.T) {
	good := `{"schema_version":1,"command":"preflight","status":"ready","capability":{"provider":"claude:print","status":"ready","verification":"preflight","reason_code":"static_admission_ready"}}`
	for _, test := range []struct{ name, data, state, code string }{
		{"ready", good, "succeeded", "static_admission_ready"},
		{"malformed", `{"error":"SECRET`, "failed", "invalid_preflight_response"},
		{"wrong command", strings.Replace(good, `"preflight","status"`, `"status","status"`, 1), "failed", "invalid_preflight_response"},
		{"wrong provider", strings.Replace(good, "claude:print", "codex:exec", 1), "failed", "invalid_preflight_response"},
		{"catalog only", strings.Replace(good, `"verification":"preflight"`, `"verification":"catalog"`, 1), "failed", "invalid_preflight_response"},
		{"blocked", `{"schema_version":1,"command":"preflight","status":"blocked","error":"SECRET_REMOTE_VALUE"}`, "failed", "provider_preparation_failed"},
		{"empty", `{}`, "failed", "invalid_preflight_response"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := probeFixtureResponse()
			response.Envelope = json.RawMessage(test.data)
			stages := Stages(&response, nil, "claude:print", "/project")
			requireProbeStage(t, stages, "resident", "succeeded", "")
			requireProbeStage(t, stages, "provider_preparation", test.state, test.code)
			requireProbeStage(t, stages, "provider_authentication", "unknown", "preflight_not_authentication")
			data, err := json.Marshal(stages)
			if err != nil || strings.Contains(string(data), "SECRET_REMOTE_VALUE") {
				t.Fatalf("provider text exposed: %s %v", data, err)
			}
		})
	}
}

func TestProbeProviderPreparationSkippedWithoutSelection(t *testing.T) {
	response := probeFixtureResponse()
	for _, test := range []struct{ provider, cwd, code string }{{"", "/project", "provider_not_selected"}, {"claude:print", "", "remote_cwd_not_selected"}, {"", "", "provider_not_selected"}} {
		stages := Stages(&response, nil, test.provider, test.cwd)
		requireProbeStage(t, stages, "provider_preparation", "skipped", test.code)
		requireProbeStage(t, stages, "resident", "succeeded", "")
	}
}

func TestProbeStagesPreserveJoinedFaultsAndBoundUnknownCodes(t *testing.T) {
	stages := Stages(nil, errors.Join(&sshtransport.Error{Code: "agent_unavailable"}, &connretry.OperationError{Code: "root_unavailable"}), "claude:print", "/project")
	requireProbeStage(t, stages, "authentication", "failed", "agent_unavailable")
	requireProbeStage(t, stages, "root", "failed", "root_unavailable")
	stages = Stages(nil, &sshtransport.Error{Code: "SECRET_CODE"}, "claude:print", "/project")
	requireProbeStage(t, stages, "endpoint", "failed", "ssh_transport_failed")
}
