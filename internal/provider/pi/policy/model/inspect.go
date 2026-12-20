package model

import (
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	providerpolicysource "github.com/hishamkaram/delegation-layer/internal/provider/policysource"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
)

const (
	Kind = "models-config"
)

// inspectModelsConfig observes Pi's model configuration without resolving
// credentials. Pi treats values beginning with "!" as shell commands when it
// resolves API keys and headers, so those values are rejected before the
// profile is admitted. The persisted digest is calculated over a
// credential-blind projection: known model topology and endpoint fields are
// retained, while API keys, header values, and unknown string values are
// represented only by their type/presence. The ordinary preflight rebuild
// therefore detects policy-relevant changes without persisting secrets or a
// digest of their bytes.
func Inspect(agentDir string) (effectivepolicy.PolicySourceDigest, error) {
	path := filepath.Join(agentDir, "models.json")
	source, err := providerpolicysource.ReadPolicySource(path)
	result := effectivepolicy.PolicySourceDigest{Path: path, Kind: Kind, Present: source.Present}
	if err != nil {
		return effectivepolicy.PolicySourceDigest{}, fmt.Errorf("%w: inspect Pi models config: %w", picontract.ErrUnsupportedProfile, err)
	}
	if !source.Present {
		return result, nil
	}
	if structureErr := controlrecord.ValidateJSONStructure(source.Data); structureErr != nil {
		return effectivepolicy.PolicySourceDigest{}, fmt.Errorf("%w: invalid Pi models config: %w", picontract.ErrUnsupportedProfile, structureErr)
	}
	var value any
	if decodeErr := json.Unmarshal(source.Data, &value); decodeErr != nil {
		return effectivepolicy.PolicySourceDigest{}, fmt.Errorf("%w: decode Pi models config: %w", picontract.ErrUnsupportedProfile, decodeErr)
	}
	if rejectErr := rejectCommandConfigValues(value, "models.json"); rejectErr != nil {
		return effectivepolicy.PolicySourceDigest{}, fmt.Errorf("%w: %w", picontract.ErrUnsupportedProfile, rejectErr)
	}
	projection := projectModelConfigValue(value, "", false, false)
	encoded, err := controlrecord.MarshalCanonical(projection)
	if err != nil {
		return effectivepolicy.PolicySourceDigest{}, fmt.Errorf("%w: project Pi models config: %w", picontract.ErrUnsupportedProfile, err)
	}
	result.SHA256 = taskdigest.ComputeSHA256(encoded)
	return result, nil
}
