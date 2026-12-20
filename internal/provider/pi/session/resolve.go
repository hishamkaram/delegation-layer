package session

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pienv "github.com/hishamkaram/delegation-layer/internal/provider/pi/environment"
	pipath "github.com/hishamkaram/delegation-layer/internal/provider/pi/nativepath"
	pisettings "github.com/hishamkaram/delegation-layer/internal/provider/pi/policy/settings"
	providerpolicysource "github.com/hishamkaram/delegation-layer/internal/provider/policysource"
)

func Resolve(environment pienv.Profile, workspace string) (string, error) {
	if environment.SessionDirExplicit {
		return environment.SessionDir, nil
	}
	configured := ""
	for _, path := range []string{
		filepath.Join(environment.AgentDir, "settings.json"),
		filepath.Join(workspace, ".pi", "settings.json"),
	} {
		value, present, err := configuredSessionDirectory(path, environment.Home)
		if err != nil {
			return "", err
		}
		if present {
			configured = value
		}
	}
	if configured == "" {
		return defaultSessionDirectory(environment.AgentDir, workspace)
	}
	resolved, err := pipath.Normalize(configured, environment.Home)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(workspace, resolved)
	}
	canonical, err := config.CanonicalizePath(resolved)
	if err != nil {
		return "", fmt.Errorf("%w: invalid configured Pi session directory", picontract.ErrUnsupportedProfile)
	}
	if err = pipath.ValidateExistingDirectory(canonical, "Pi session"); err != nil {
		return "", err
	}
	return canonical, nil
}

func configuredSessionDirectory(path, home string) (string, bool, error) {
	source, err := providerpolicysource.ReadPolicySource(path)
	if err != nil {
		return "", false, fmt.Errorf("%w: inspect Pi session directory setting: %w", picontract.ErrUnsupportedProfile, err)
	}
	if !source.Present {
		return "", false, nil
	}
	data := pisettings.StripUTF8BOM(source.Data)
	if err = controlrecord.ValidateJSONStructure(data); err != nil {
		return "", false, fmt.Errorf("%w: invalid Pi settings config: %w", picontract.ErrUnsupportedProfile, err)
	}
	var settings map[string]json.RawMessage
	if err = json.Unmarshal(data, &settings); err != nil || settings == nil {
		return "", false, fmt.Errorf("%w: Pi settings config must be an object", picontract.ErrUnsupportedProfile)
	}
	raw, present := settings["sessionDir"]
	if !present || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", present, nil
	}
	var value string
	if err = json.Unmarshal(raw, &value); err != nil {
		return "", false, fmt.Errorf("%w: Pi sessionDir setting must be a string or null", picontract.ErrUnsupportedProfile)
	}
	normalized, err := pipath.Normalize(value, home)
	if err != nil {
		return "", false, err
	}
	return normalized, true, nil
}
