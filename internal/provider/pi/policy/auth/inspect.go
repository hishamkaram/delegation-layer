package auth

import (
	"cmp"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	providerpolicysource "github.com/hishamkaram/delegation-layer/internal/provider/policysource"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
)

const (
	piAuthConfigKind = "auth-config"
)

type piAuthProjection struct {
	Provider   string `json:"provider"`
	Type       string `json:"type"`
	KeyCommand bool   `json:"key_command"`
}

// inspectAuthConfig checks only the credential shape and command marker. Pi
// resolves an API-key value beginning with "!" by executing it as a shell
// command, including when that value comes from auth.json. The projection
// records provider/type/command presence only; OAuth and API-key bytes are
// never hashed or persisted. Its digest is nevertheless bound into the
// effective policy so a fresh preflight notices source changes.
func Inspect(agentDir string) (effectivepolicy.PolicySourceDigest, error) {
	path := filepath.Join(agentDir, "auth.json")
	source, err := providerpolicysource.ReadPolicySource(path)
	result := effectivepolicy.PolicySourceDigest{Path: path, Kind: piAuthConfigKind, Present: source.Present}
	if err != nil {
		return effectivepolicy.PolicySourceDigest{}, fmt.Errorf("%w: inspect Pi authentication config: %w", picontract.ErrUnsupportedProfile, err)
	}
	if !source.Present {
		return result, nil
	}
	projection, projectionErr := projectAuthConfig(source.Data)
	if projectionErr != nil {
		return effectivepolicy.PolicySourceDigest{}, projectionErr
	}
	encoded, err := controlrecord.MarshalCanonical(projection)
	if err != nil {
		return effectivepolicy.PolicySourceDigest{}, err
	}
	result.SHA256 = taskdigest.ComputeSHA256(encoded)
	return result, nil
}

func projectAuthConfig(data []byte) ([]piAuthProjection, error) {
	if err := controlrecord.ValidateJSONStructure(data); err != nil {
		return nil, fmt.Errorf("%w: invalid Pi authentication config: %w", picontract.ErrUnsupportedProfile, err)
	}
	var entries map[string]json.RawMessage
	if decodeErr := json.Unmarshal(data, &entries); decodeErr != nil || entries == nil {
		return nil, fmt.Errorf("%w: Pi authentication config must be an object", picontract.ErrUnsupportedProfile)
	}
	projection := make([]piAuthProjection, 0, len(entries))
	for provider, raw := range entries {
		entry, entryErr := projectAuthEntry(raw)
		if entryErr != nil {
			return nil, entryErr
		}
		entry.Provider = provider
		projection = append(projection, entry)
	}
	slices.SortFunc(projection, func(left, right piAuthProjection) int { return cmp.Compare(left.Provider, right.Provider) })
	return projection, nil
}

func projectAuthEntry(raw json.RawMessage) (piAuthProjection, error) {
	var entry map[string]json.RawMessage
	if decodeErr := json.Unmarshal(raw, &entry); decodeErr != nil || entry == nil {
		return piAuthProjection{}, fmt.Errorf("%w: Pi authentication entry is not an object", picontract.ErrUnsupportedProfile)
	}
	typeRaw, ok := entry["type"]
	if !ok {
		return piAuthProjection{}, fmt.Errorf("%w: Pi authentication entry has no type", picontract.ErrUnsupportedProfile)
	}
	var credentialType string
	if decodeErr := json.Unmarshal(typeRaw, &credentialType); decodeErr != nil || credentialType == "" {
		return piAuthProjection{}, fmt.Errorf("%w: Pi authentication entry has an invalid type", picontract.ErrUnsupportedProfile)
	}
	if keyRaw, exists := entry["key"]; exists {
		var key string
		if decodeErr := json.Unmarshal(keyRaw, &key); decodeErr != nil {
			return piAuthProjection{}, fmt.Errorf("%w: Pi authentication key has an invalid shape", picontract.ErrUnsupportedProfile)
		}
		if strings.HasPrefix(key, "!") {
			return piAuthProjection{}, fmt.Errorf("%w: Pi authentication config contains a command-valued API key", picontract.ErrUnsupportedProfile)
		}
	}
	return piAuthProjection{Type: credentialType}, nil
}
