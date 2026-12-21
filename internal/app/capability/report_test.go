package capability

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	admissioncapability "github.com/hishamkaram/delegation-layer/internal/admission/capability"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/execution"
)

func TestCapabilitiesRejectsHistoricalOnlyProvider(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run(true, &stdout, &stderr, nativecatalog.New(), config.ProviderFixture)
	if code != 2 {
		t.Fatalf("historical provider exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var response Response
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Capability.Status != StatusUnsupported || response.Error == "" || stderr.Len() != 0 {
		t.Fatalf("unexpected historical-provider response: stdout=%q stderr=%q response=%+v", stdout.String(), stderr.String(), response)
	}
	if response.Capability.RequiredFlags == nil {
		t.Fatalf("historical provider omitted empty required_flags array: %+v", response.Capability)
	}
	if response.Capability.Continuation != string(providercontract.ContinuationUnsupported) {
		t.Fatalf("historical provider omitted unsupported continuation mode: %+v", response.Capability)
	}
}

func TestRuntimeCapabilityReportRequiresObservedBehaviorForReady(t *testing.T) {
	digest := strings.Repeat("a", 64)
	candidate := providercandidate.ProfileCandidate{
		Inspection: &providerinspection.InspectionDefinition{
			ExecutableSHA256: digest,
			Runtime: &providerinspection.RuntimeProbeDefinition{
				ExecutableSHA256: digest,
				HelpArgs:         []string{"exec"},
				RequiredFlags:    []string{"--json", "--sandbox"},
			},
		},
	}
	profile := providerprofile.PreparedProfile{
		Plan:            execution.Plan{Executable: "/absolute/provider"},
		ObservedVersion: "release-without-a-policy-pin",
	}
	description := providercontract.Description{
		ID:               "example:run",
		SupportedModes:   []string{"read-only", "workspace-write"},
		SupportedOptions: []string{providercontract.OptionContinuation},
		ReadOnly:         providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativeSandbox, Containment: providercontract.ReadOnlyProviderOwned},
	}
	report := Runtime("example:run", description, admissioncapability.RuntimeCapabilityFor(candidate, profile))
	if report.Status != StatusReady || report.Verification != VerificationRuntime {
		t.Fatalf("runtime probe did not produce ready report: %+v", report)
	}
	if report.Version != profile.ObservedVersion || report.ExecutableSHA256 != digest || len(report.RequiredFlags) != 2 {
		t.Fatalf("runtime observations were not projected: %+v", report)
	}
	if !slices.Equal(report.SupportedModes, description.SupportedModes) || !slices.Equal(report.SupportedOptions, description.SupportedOptions) || report.ReadOnly != description.ReadOnly {
		t.Fatalf("static capability metadata was not projected: %+v", report)
	}
	if report.LiveAcceptance.Status != AcceptanceNotRun {
		t.Fatalf("runtime probe claimed live acceptance: %+v", report.LiveAcceptance)
	}
}

func TestRuntimeCapabilityReportDoesNotClaimReadyWithoutProbe(t *testing.T) {
	report := Runtime("example:run", providercontract.Description{ID: "example:run"}, admissioncapability.RuntimeCapabilityFor(providercandidate.ProfileCandidate{}, providerprofile.PreparedProfile{ObservedVersion: "arbitrary-release"}))
	if report.Status != StatusUnknown || report.Verification != VerificationCatalog || report.ReasonCode != ReasonNotRun {
		t.Fatalf("static profile claimed runtime readiness: %+v", report)
	}
}

func TestRuntimeCapabilityOmitsOversizedVersionObservation(t *testing.T) {
	digest := strings.Repeat("a", 64)
	candidate := providercandidate.ProfileCandidate{Inspection: &providerinspection.InspectionDefinition{Runtime: &providerinspection.RuntimeProbeDefinition{ExecutableSHA256: digest}}}
	profile := providerprofile.PreparedProfile{ObservedVersion: strings.Repeat("v", maxCapabilityVersionBytes+1)}
	report := Runtime("example:run", providercontract.Description{ID: "example:run"}, admissioncapability.RuntimeCapabilityFor(candidate, profile))
	if report.Status != StatusReady || report.Version != "" {
		t.Fatalf("oversized version was not omitted from the bounded projection: %+v", report)
	}
}

func TestCapabilityJSONRejectsOversizedDiagnostics(t *testing.T) {
	response := Response{
		SchemaVersion: commandoutput.SchemaVersion,
		Command:       "capabilities",
		Capability: Report{
			Contract:      providercontract.RuntimeInspectionRevision,
			Provider:      "example:run",
			Status:        StatusUnknown,
			Verification:  VerificationCatalog,
			RequiredFlags: []string{strings.Repeat("x", commandoutput.MaxJSONResponseBytes)},
			ReasonCode:    ReasonNotRun,
			LiveAcceptance: LiveAcceptance{
				Status:         AcceptanceNotRun,
				Authentication: AuthenticationUnknown,
				ReasonCode:     ReasonNotRun,
			},
		},
	}
	if err := writeCapabilityJSON(&bytes.Buffer{}, response); !errors.Is(err, commandoutput.ErrJSONResponseTooLarge) {
		t.Fatalf("oversized capability response error=%v, want %v", err, commandoutput.ErrJSONResponseTooLarge)
	}
}
