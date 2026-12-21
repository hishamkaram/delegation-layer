package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	agyinventory "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/inventory"
	agyproject "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/project"
	agysettings "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/settings"
)

func validatePolicySources(inventory agyinventory.PolicyInventory) (agysettings.Settings, error) {
	settings, err := agysettings.ParseSettings([]byte(`{}`))
	if err != nil {
		return agysettings.Settings{}, err
	}
	for _, source := range inventory.Sources {
		if !source.Present {
			continue
		}
		if source.Kind == agyinventory.KindSettings {
			settings, err = agysettings.ParseSettings(source.Data)
		} else {
			err = validateOtherPolicySource(source)
		}
		if err != nil {
			return agysettings.Settings{}, fmt.Errorf("policy source %s: %w", source.Path, err)
		}
	}
	return settings, nil
}

func validateOtherPolicySource(source agyinventory.InventorySource) error {
	switch source.Kind {
	case agyinventory.KindSharedConfig:
		return validateSharedConfig(source.Data)
	case agyinventory.KindProject:
		return agyproject.ValidateDefault(source.Data)
	case agyinventory.KindDefaultID:
		if strings.TrimSpace(string(source.Data)) != agyproject.DefaultID {
			return agycontract.PolicyError("unsupported default project identity")
		}
	case agyinventory.KindProjectMap:
		return agycontract.PolicyError("project mappings are not supported by this profile")
	case agyinventory.KindRule, agyinventory.KindMetadata:
		// Rules are model context, not a grant of tool or filesystem privileges.
	case agyinventory.KindHook, agyinventory.KindMCP, agyinventory.KindPlugin, agyinventory.KindAgent, agyinventory.KindSkill, agyinventory.KindWorkflow, agyinventory.KindKeybindings, agyinventory.KindCustomization:
		if len(source.Data) != 0 {
			return agycontract.PolicyError("nonempty extension/control source is unsupported")
		}
	case agyinventory.KindSettings:
		return agycontract.PolicyError("settings must use the typed settings parser")
	default:
		return agycontract.PolicyError("unknown policy source kind")
	}
	return nil
}

func validateSharedConfig(data []byte) error {
	if !utf8.Valid(data) || controlrecord.ValidateJSONStructure(data) != nil {
		return agycontract.PolicyError("invalid shared settings JSON")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return agycontract.PolicyError("shared settings must be an object")
	}
	if len(fields) == 0 {
		return nil
	}
	value, ok := fields["userSettings"]
	if !ok || len(fields) != 1 || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		return agycontract.PolicyError("unsupported shared settings fields")
	}
	return validateSharedUserSettings(value)
}

func validateSharedUserSettings(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return agycontract.PolicyError("shared user settings must be an object")
	}
	for key, value := range fields {
		if key != "remoteControlHostname" || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return agycontract.PolicyError("unsupported shared user setting")
		}
		var hostname string
		if err := json.Unmarshal(value, &hostname); err != nil || strings.ContainsRune(hostname, '\x00') {
			return agycontract.PolicyError("invalid remote-control display hostname")
		}
	}
	return nil
}
