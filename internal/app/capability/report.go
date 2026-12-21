package capability

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"

	admissioncapability "github.com/hishamkaram/delegation-layer/internal/admission/capability"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
)

const (
	StatusUnknown         = "unknown"
	StatusReady           = "ready"
	StatusUnsupported     = "unsupported"
	VerificationCatalog   = "catalog"
	VerificationRuntime   = "runtime"
	ReasonNotRun          = "runtime_probe_not_run"
	ReasonReady           = "required_behavior_observed"
	ReasonUnavailable     = "provider_unavailable"
	AcceptanceNotRun      = "not_run"
	AcceptanceBlocked     = "blocked"
	AuthenticationUnknown = "unknown"
	AuthenticationBlocked = "blocked"
	// maxCapabilityVersionBytes bounds the serialized observation carried in a
	// dispatch response. It is an output bound, not a provider release policy.
	maxCapabilityVersionBytes = 4 * 1024
)

// Response is the side-effect-free provider contract response. It
// describes the compiled adapter contract and explicitly distinguishes that
// declaration from a runtime probe or live provider acceptance.
type Response struct {
	SchemaVersion int    `json:"schema_version"`
	Command       string `json:"command"`
	Capability    Report `json:"capability"`
	Error         string `json:"error,omitempty"`
}

// Report is the provider-neutral readiness projection consumed by
// agents. Runtime versions and executable digests are observations only; they
// never authorize a release or replace behavioral checks.
type Report struct {
	ProviderExecutable string                                  `json:"provider_executable,omitempty"`
	Interaction        taskinteraction.InteractionCapabilities `json:"interaction"`
	Contract           string                                  `json:"contract"`
	Provider           string                                  `json:"provider"`
	Status             string                                  `json:"status"`
	Verification       string                                  `json:"verification"`
	Continuation       string                                  `json:"continuation"`
	SupportedModes     []string                                `json:"supported_modes"`
	SupportedOptions   []string                                `json:"supported_options"`
	RequiredOptions    []string                                `json:"required_options,omitempty"`
	ReadOnly           providercontract.ReadOnlyCapability     `json:"read_only"`
	Version            string                                  `json:"version,omitempty"`
	ExecutableSHA256   string                                  `json:"executable_sha256,omitempty"`
	HelpArgs           []string                                `json:"help_args,omitempty"`
	RequiredFlags      []string                                `json:"required_flags"`
	ReasonCode         string                                  `json:"reason_code"`
	LiveAcceptance     LiveAcceptance                          `json:"live_acceptance"`
}

// LiveAcceptance keeps authentication and real-provider proof separate
// from local capability compatibility. A capability result cannot claim live
// acceptance when this value is not_run or blocked.
type LiveAcceptance struct {
	Status         string `json:"status"`
	Authentication string `json:"authentication"`
	ReasonCode     string `json:"reason_code"`
}

func Run(jsonOutput bool, stdout, stderr io.Writer, catalog commonprovider.Catalog, providerID string) int {
	response, lookupErr := Observe(catalog, providerID)

	if jsonOutput {
		if err := writeCapabilityJSON(stdout, response); err != nil {
			return commandoutput.ProviderError(stderr, err)
		}
		if lookupErr != nil {
			return 2
		}
		return 0
	}
	if err := writeCapabilityHuman(stdout, response); err != nil {
		return 1
	}
	if lookupErr != nil {
		return commandoutput.CLIError(stderr, fmt.Errorf("provider capability unavailable"), 2)
	}
	return 0
}

func Observe(catalog commonprovider.Catalog, providerID string) (Response, error) {
	response := Response{
		SchemaVersion: commandoutput.SchemaVersion,
		Command:       "capabilities",
		Capability: Report{
			Contract:         providercontract.RuntimeInspectionRevision,
			Provider:         providerID,
			Status:           StatusUnsupported,
			Verification:     VerificationCatalog,
			Continuation:     string(providercontract.ContinuationUnsupported),
			SupportedModes:   []string{},
			SupportedOptions: []string{},
			RequiredFlags:    []string{},
			ReasonCode:       ReasonUnavailable,
			LiveAcceptance: LiveAcceptance{
				Status:         AcceptanceNotRun,
				Authentication: AuthenticationUnknown,
				ReasonCode:     ReasonNotRun,
			},
		},
	}
	registration, err := catalog.Lookup(providerID)
	if err == nil && (!registration.Description.Discoverable || registration.Prepare == nil) {
		err = fmt.Errorf("%w: %s has no launch profile", providercontract.ErrProfileUnavailable, providerID)
	}
	if err != nil {
		response.Error = err.Error()
	} else {
		response.Capability = Declared(registration.Description)
	}

	return response, err
}

func Declared(description providercontract.Description) Report {
	return Report{
		Contract:         providercontract.RuntimeInspectionRevision,
		Provider:         description.ID,
		Status:           StatusUnknown,
		Verification:     VerificationCatalog,
		Continuation:     capabilityContinuation(description),
		SupportedModes:   cloneCapabilityStrings(description.SupportedModes),
		SupportedOptions: cloneCapabilityStrings(description.SupportedOptions),
		RequiredOptions:  cloneCapabilityStrings(description.RequiredOptions),
		ReadOnly:         description.ReadOnly,
		Interaction:      description.Interaction,
		HelpArgs:         cloneCapabilityStrings(description.Runtime.HelpArgs),
		RequiredFlags:    cloneCapabilityStrings(description.Runtime.RequiredFlags),
		ReasonCode:       ReasonNotRun,
		LiveAcceptance: LiveAcceptance{
			Status:         AcceptanceNotRun,
			Authentication: AuthenticationUnknown,
			ReasonCode:     ReasonNotRun,
		},
	}
}

func capabilityContinuation(description providercontract.Description) string {
	if description.Continuation == "" {
		return string(providercontract.ContinuationUnsupported)
	}
	return string(description.Continuation)
}

func cloneCapabilityStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return slices.Clone(values)
}

func Runtime(providerID string, description providercontract.Description, runtime *admissioncapability.RuntimeCapabilityEvidence) Report {
	if runtime == nil {
		return Declared(description)
	}
	report := Report{
		Contract:         providercontract.RuntimeInspectionRevision,
		Provider:         providerID,
		Status:           StatusReady,
		Verification:     VerificationRuntime,
		Continuation:     capabilityContinuation(description),
		SupportedModes:   cloneCapabilityStrings(description.SupportedModes),
		SupportedOptions: cloneCapabilityStrings(description.SupportedOptions),
		RequiredOptions:  cloneCapabilityStrings(description.RequiredOptions),
		ReadOnly:         description.ReadOnly,
		Interaction:      description.Interaction,
		ReasonCode:       ReasonReady,
		RequiredFlags:    cloneCapabilityStrings(runtime.RequiredFlags),
		LiveAcceptance: LiveAcceptance{
			Status:         AcceptanceNotRun,
			Authentication: AuthenticationUnknown,
			ReasonCode:     ReasonNotRun,
		},
	}
	if len(runtime.Version) <= maxCapabilityVersionBytes {
		report.Version = runtime.Version
	}
	report.ExecutableSHA256 = runtime.ExecutableSHA256
	report.HelpArgs = cloneCapabilityStrings(runtime.HelpArgs)
	return report
}

func writeCapabilityJSON(w io.Writer, response Response) error {
	data, err := encodeCapabilityResponse(response)
	if err != nil {
		return err
	}
	if len(data) > commandoutput.MaxJSONResponseBytes {
		return commandoutput.ErrJSONResponseTooLarge
	}
	return commandoutput.WriteAll(w, data)
}

func encodeCapabilityResponse(response Response) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(response); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func writeCapabilityHuman(w io.Writer, response Response) error {
	line := fmt.Sprintf("command=%s provider=%s status=%s verification=%s live_acceptance=%s\n", response.Command, response.Capability.Provider, response.Capability.Status, response.Capability.Verification, response.Capability.LiveAcceptance.Status)
	return commandoutput.WriteAll(w, []byte(line))
}
