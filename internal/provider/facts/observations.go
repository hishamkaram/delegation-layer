package facts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/provider/contract"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
)

// RuntimeFacts are the nonsecret observations returned by one supervised
// capability probe. Version is whatever valid text the CLI reported; it is
// never compared with a hardcoded release or binary hash. Version and SHA256
// are optional observations: their JSON members stay present, and an empty
// value means the observation was not made.
type RuntimeFacts struct {
	Executable       string `json:"executable"`
	Version          string `json:"version"`
	SHA256           string `json:"sha256"`
	CapabilitySHA256 string `json:"capability_sha256,omitempty"`
}

// InspectionFacts is the common envelope delivered to a candidate finalizer.
// Native-only inspections retain their historical raw projection in Native;
// runtime-enabled inspections carry Runtime and may carry Native as well.
type InspectionFacts struct {
	Runtime *RuntimeFacts
	Native  json.RawMessage
}

// ValidateRuntimeFacts validates a capability observation without accepting
// arbitrary native output or release metadata.
func ValidateRuntimeFacts(facts RuntimeFacts) error {
	if !filepath.IsAbs(facts.Executable) || filepath.Clean(facts.Executable) != facts.Executable {
		return errors.New("runtime fact executable is not a clean absolute path")
	}
	if err := contract.ValidateOptionalExecutableSHA256(facts.SHA256); err != nil {
		return fmt.Errorf("runtime fact executable digest: %w", err)
	}
	if facts.CapabilitySHA256 != "" {
		if err := taskdigest.ValidateSHA256(facts.CapabilitySHA256); err != nil {
			return fmt.Errorf("runtime fact capability digest: %w", err)
		}
	}
	if facts.Version != "" {
		if err := validateRuntimeVersion(facts.Version); err != nil {
			return err
		}
		if len(facts.Version) > launchstamp.MaxProviderRuntimeEvidenceVersionBytes {
			return fmt.Errorf("runtime fact version exceeds durable evidence bound")
		}
	}
	return nil
}

func validateRuntimeVersion(version string) error {
	if strings.TrimSpace(version) == "" || !utf8.ValidString(version) {
		return errors.New("runtime fact version is blank or invalid UTF-8")
	}
	for _, character := range version {
		if character < 0x20 || character == 0x7f {
			return errors.New("runtime fact version contains control characters")
		}
	}
	return nil
}

// EncodeInspectionFacts creates the canonical envelope consumed by provider
// finalizers. Native may be nil for a runtime-only provider.
func EncodeInspectionFacts(runtime RuntimeFacts, native json.RawMessage) (json.RawMessage, error) {
	if err := ValidateRuntimeFacts(runtime); err != nil {
		return nil, err
	}
	if native != nil {
		if err := controlrecord.ValidateJSONStructure(native); err != nil {
			return nil, err
		}
	}
	fields := map[string]json.RawMessage{}
	runtimeBytes, err := controlrecord.MarshalCanonical(runtime)
	if err != nil {
		return nil, err
	}
	fields["runtime"] = bytes.TrimSpace(runtimeBytes)
	if native != nil {
		fields["native"] = bytes.TrimSpace(append([]byte(nil), native...))
	}
	encoded, err := controlrecord.MarshalCanonical(fields)
	if err != nil {
		return nil, err
	}
	return encoded, nil
}

// DecodeInspectionFacts accepts the runtime envelope and preserves legacy
// native-only projections for existing historical interpreters.
func DecodeInspectionFacts(data []byte) (InspectionFacts, error) {
	if err := controlrecord.ValidateJSONStructure(data); err != nil {
		return InspectionFacts{}, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return InspectionFacts{}, errors.New("inspection facts must be an object")
	}
	runtimeRaw, hasRuntime := fields["runtime"]
	if !hasRuntime {
		return InspectionFacts{Native: append(json.RawMessage(nil), data...)}, nil
	}
	for key := range fields {
		if key != "runtime" && key != "native" {
			return InspectionFacts{}, fmt.Errorf("unknown inspection facts field %q", key)
		}
	}
	var runtime RuntimeFacts
	if err := controlrecord.DecodeStrict(runtimeRaw, &runtime); err != nil {
		return InspectionFacts{}, err
	}
	if err := ValidateRuntimeFacts(runtime); err != nil {
		return InspectionFacts{}, err
	}
	native := fields["native"]
	if native != nil {
		if err := controlrecord.ValidateJSONStructure(native); err != nil {
			return InspectionFacts{}, err
		}
		native = append(json.RawMessage(nil), native...)
	}
	return InspectionFacts{Runtime: &runtime, Native: native}, nil
}
