package settings

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	providerpolicysource "github.com/hishamkaram/delegation-layer/internal/provider/policysource"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
)

const (
	GlobalKind  = "global-settings-config"
	ProjectKind = "project-settings-config"
)

// inspectSettingsConfig records the credential-blind settings that Pi merges
// before selecting a provider, model, thinking level, retry policy, and
// runtime behavior. The adapter passes explicit values when the caller has
// selected them, but defaults remain effective for fresh tasks; both the
// global and project files therefore belong to the queued-task policy
// snapshot. Secret-bearing keys retain only their shape and presence.
func Inspect(path, kind string) (effectivepolicy.PolicySourceDigest, error) {
	source, err := providerpolicysource.ReadPolicySource(path)
	result := effectivepolicy.PolicySourceDigest{Path: path, Kind: kind, Present: source.Present}
	if err != nil {
		return effectivepolicy.PolicySourceDigest{}, fmt.Errorf("%w: inspect Pi settings config: %w", picontract.ErrUnsupportedProfile, err)
	}
	if !source.Present {
		return result, nil
	}
	data := StripUTF8BOM(source.Data)
	if structureErr := controlrecord.ValidateJSONStructure(data); structureErr != nil {
		return effectivepolicy.PolicySourceDigest{}, fmt.Errorf("%w: invalid Pi settings config: %w", picontract.ErrUnsupportedProfile, structureErr)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if decodeErr := decoder.Decode(&value); decodeErr != nil {
		return effectivepolicy.PolicySourceDigest{}, fmt.Errorf("%w: decode Pi settings config: %w", picontract.ErrUnsupportedProfile, decodeErr)
	}
	if _, ok := value.(map[string]any); !ok {
		return effectivepolicy.PolicySourceDigest{}, fmt.Errorf("%w: Pi settings config must be an object", picontract.ErrUnsupportedProfile)
	}
	projection := projectSettingsValue(value, "")
	encoded, err := controlrecord.MarshalCanonical(projection)
	if err != nil {
		return effectivepolicy.PolicySourceDigest{}, fmt.Errorf("%w: project Pi settings config: %w", picontract.ErrUnsupportedProfile, err)
	}
	result.SHA256 = taskdigest.ComputeSHA256(encoded)
	return result, nil
}
