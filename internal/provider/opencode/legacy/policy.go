package legacy

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	ocenv "github.com/hishamkaram/delegation-layer/internal/provider/opencode/environment"
	oclaunch "github.com/hishamkaram/delegation-layer/internal/provider/opencode/launch"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/legacypermission"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/nativemode"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func NativePolicyDigest(mode string, native json.RawMessage) (string, error) {
	switch mode {
	case oclaunch.ModeReadOnly:
		digest, err := legacypermission.ValidateReadOnly(native)
		if err != nil {
			return "", fmt.Errorf("%w: %w", nativemode.ErrUnsupportedProfile, err)
		}
		return digest, nil
	case oclaunch.ModeWorkspaceWrite:
		digest, err := legacypermission.ValidateWorkspaceWrite(native)
		if err != nil {
			return "", fmt.Errorf("%w: %w", nativemode.ErrUnsupportedProfile, err)
		}
		return digest, nil
	default:
		return "", fmt.Errorf("%w: unsupported OpenCode policy mode", nativemode.ErrUnsupportedProfile)
	}
}

func ConfigureInspection(definition providerinspection.InspectionDefinition, mode, workspace string) (providerinspection.InspectionDefinition, error) {
	var projector func([]byte) (json.RawMessage, error)
	switch mode {
	case oclaunch.ModeReadOnly:
		projector = legacypermission.ProjectReadOnly
	case oclaunch.ModeWorkspaceWrite:
		projector = func(native []byte) (json.RawMessage, error) {
			return legacypermission.ProjectWorkspaceWrite(native, workspace)
		}
	default:
		return providerinspection.InspectionDefinition{}, fmt.Errorf("%w: unsupported OpenCode policy mode", nativemode.ErrUnsupportedProfile)
	}
	definition.Arguments = []string{"debug", "config", "--pure"}
	definition.Project = projector
	snapshot, _, err := definition.Snapshot()
	if err != nil {
		return providerinspection.InspectionDefinition{}, fmt.Errorf("%w: %s policy inspection: %w", nativemode.ErrUnsupportedProfile, mode, err)
	}
	return snapshot, nil
}

func EffectivePolicy(request taskspec.TaskRecord, environment ocenv.Profile, runtimeSHA256, nativeConfigSHA256 string) (effectivepolicy.EffectiveConfig, error) {
	if err := providercontract.ValidateOptionalExecutableSHA256(runtimeSHA256); err != nil {
		return effectivepolicy.EffectiveConfig{}, fmt.Errorf("%w: runtime identity: %w", nativemode.ErrUnsupportedProfile, err)
	}
	if nativeConfigSHA256 != "" {
		if err := taskdigest.ValidateSHA256(nativeConfigSHA256); err != nil {
			return effectivepolicy.EffectiveConfig{}, fmt.Errorf("%w: native policy identity: %w", nativemode.ErrUnsupportedProfile, err)
		}
	}
	details := &effectivepolicy.PolicyDetails{
		ProfileRevision: oclaunch.ProfileRevision,
		RuntimeSHA256:   runtimeSHA256,
		Workspace:       request.CanonicalCwd,
		WritableRoots:   slices.Clone(environment.WritableRoots),
	}
	effective := effectivepolicy.EffectiveConfig{
		Containment: request.Mode,
		Approval:    "direct-cli",
		Policy:      details,
	}
	encoded, err := controlrecord.MarshalCanonical(struct {
		Containment        string                         `json:"containment"`
		Approval           string                         `json:"approval"`
		Policy             *effectivepolicy.PolicyDetails `json:"policy,omitempty"`
		NativeConfigSHA256 string                         `json:"native_config_sha256,omitempty"`
	}{
		Containment:        effective.Containment,
		Approval:           effective.Approval,
		Policy:             effective.Policy,
		NativeConfigSHA256: nativeConfigSHA256,
	})
	if err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	effective.Digest = taskdigest.ComputeSHA256(encoded)
	if err = effectivepolicy.ValidateEffectiveConfig(effective); err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	return effective, nil
}
