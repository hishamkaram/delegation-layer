package capability_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	capabilityview "github.com/hishamkaram/delegation-layer/internal/app/capability"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

func TestCapabilitiesJSONIsBoundedDeterministicAndDoesNotInspectHost(t *testing.T) {
	t.Setenv("HOME", filepath.Join(t.TempDir(), "missing-home"))
	first, firstResponse := capabilitiesJSON(t)
	second, _ := capabilitiesJSON(t)
	if !bytes.Equal(first, second) {
		t.Fatalf("capability output changed between calls:\n%s\n%s", first, second)
	}
	if len(first) > commandoutput.MaxJSONResponseBytes {
		t.Fatalf("capability response exceeded bound: %d", len(first))
	}
	assertDeclaredCapability(t, firstResponse)
	assertNoTaskFields(t, first)
}

func capabilitiesJSON(t *testing.T) ([]byte, capabilityview.Response) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := app.Run([]string{"capabilities", "--provider", "pi:json", "--json"}, &stdout, &stderr, app.Dependencies{}); code != 0 {
		t.Fatalf("capabilities failed: code=%d output=%q", code, stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("capabilities wrote stderr: %q", stderr.String())
	}
	var response capabilityview.Response
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return stdout.Bytes(), response
}

func assertDeclaredCapability(t *testing.T, response capabilityview.Response) {
	t.Helper()
	if response.SchemaVersion != commandoutput.SchemaVersion || response.Command != "capabilities" {
		t.Fatalf("unexpected response envelope: %+v", response)
	}
	capability := response.Capability
	if capability.Provider != "pi:json" || capability.Status != capabilityview.StatusUnknown || capability.Verification != capabilityview.VerificationCatalog {
		t.Fatalf("unexpected declaration: %+v", capability)
	}
	if capability.Contract != providercontract.RuntimeInspectionRevision || len(capability.RequiredFlags) == 0 {
		t.Fatalf("capability contract is incomplete: %+v", capability)
	}
	if capability.Continuation != string(providercontract.ContinuationNative) {
		t.Fatalf("continuation contract is incomplete: %+v", capability)
	}
	if !slices.Equal(capability.SupportedModes, []string{"read-only", "workspace-write"}) || !slices.Equal(capability.SupportedOptions, []string{"continuation", "effort", "interactive", "model"}) {
		t.Fatalf("static request metadata is incomplete: %+v", capability)
	}
	wantReadOnly := providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyToolAllowlist, Containment: providercontract.ReadOnlyProviderOwned}
	if capability.ReadOnly != wantReadOnly {
		t.Fatalf("read-only metadata is incomplete: %+v", capability.ReadOnly)
	}
	if capability.LiveAcceptance.Status != capabilityview.AcceptanceNotRun || capability.LiveAcceptance.Authentication != capabilityview.AuthenticationUnknown {
		t.Fatalf("static command claimed live proof: %+v", capability.LiveAcceptance)
	}
}

func assertNoTaskFields(t *testing.T, data []byte) {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"task_id", "admission", "liveness", "publication", "supervisor"} {
		if _, found := fields[forbidden]; found {
			t.Fatalf("capability response contains task field %q: %s", forbidden, data)
		}
	}
}

func TestCapabilitiesUnknownProviderReturnsMachineReadableRejection(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"capabilities", "--provider", "missing:provider", "--json"}, &stdout, &stderr, app.Dependencies{})
	if code != 2 {
		t.Fatalf("unknown provider exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var response capabilityview.Response
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Capability.Status != capabilityview.StatusUnsupported || response.Capability.ReasonCode != capabilityview.ReasonUnavailable {
		t.Fatalf("unexpected unknown-provider capability: %+v", response.Capability)
	}
	if response.Capability.RequiredFlags == nil {
		t.Fatalf("unknown provider omitted empty required_flags array: %+v", response.Capability)
	}
	if response.Capability.LiveAcceptance.Status != capabilityview.AcceptanceNotRun {
		t.Fatalf("unknown provider claimed live acceptance: %+v", response.Capability.LiveAcceptance)
	}
	if response.Capability.Continuation != string(providercontract.ContinuationUnsupported) {
		t.Fatalf("unknown provider omitted unsupported continuation mode: %+v", response.Capability)
	}
	if response.Capability.ReadOnly.Supported || response.Capability.ReadOnly.Mechanism != "" || response.Capability.ReadOnly.Containment != "" {
		t.Fatalf("unknown provider claimed read-only support: %+v", response.Capability.ReadOnly)
	}
	if response.Error == "" || stderr.Len() != 0 {
		t.Fatalf("unexpected unknown-provider streams: stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}

func TestCapabilitiesDoesNotCreateState(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	if code := app.Run([]string{"capabilities", "--provider", "opencode:run", "--root", root, "--json"}, &bytes.Buffer{}, &bytes.Buffer{}, app.Dependencies{}); code != 0 {
		t.Fatalf("capabilities failed: %d", code)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("capabilities created state root: %v", err)
	}
}
