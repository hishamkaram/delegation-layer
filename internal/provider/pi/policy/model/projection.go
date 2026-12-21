package model

import (
	"fmt"
	"strings"
)

func rejectCommandConfigValues(value any, path string) error {
	switch typed := value.(type) {
	case string:
		if strings.HasPrefix(typed, "!") {
			return fmt.Errorf("pi models config contains a command-valued setting at %s", path)
		}
	case []any:
		for index, child := range typed {
			if err := rejectCommandConfigValues(child, fmt.Sprintf("%s[%d]", path, index)); err != nil {
				return err
			}
		}
	case map[string]any:
		for key, child := range typed {
			if err := rejectCommandConfigValues(child, path+"."+key); err != nil {
				return err
			}
		}
	}
	return nil
}

// projectModelConfigValue returns the nonsecret model-policy observation used
// in the effective configuration. Safe schema fields retain their values so
// endpoint/model changes are noticed; credential-bearing fields and unknown
// strings retain only shape and presence. `redact` is inherited by header and
// credential objects, while `safe` is inherited by schema subobjects whose
// string values are known to be policy metadata.
func projectModelConfigValue(value any, key string, redact, safe bool) any {
	if modelConfigSensitiveKey(key) || strings.EqualFold(key, "headers") {
		redact = true
	}
	if modelConfigSafeMapKey(key) {
		safe = true
	}
	return projectModelValue(value, key, redact, safe)
}

func projectModelValue(value any, key string, redact, safe bool) any {
	switch typed := value.(type) {
	case nil:
		if redact {
			return map[string]any{"type": "null"}
		}
		return nil
	case string:
		if redact {
			return map[string]any{"configured": true, "type": "string"}
		}
		if safe || modelConfigSafeStringKey(key) {
			return typed
		}
		return map[string]any{"type": "string"}
	case bool:
		if redact {
			return map[string]any{"type": "boolean"}
		}
		return typed
	case float64:
		if redact {
			return map[string]any{"type": "number"}
		}
		return typed
	case []any:
		return projectModelArray(typed, key, redact, safe)
	case map[string]any:
		return projectModelMap(typed, redact, safe)
	default:
		return map[string]any{"type": fmt.Sprintf("%T", typed)}
	}
}

func projectModelArray(values []any, key string, redact, safe bool) []any {
	projected := make([]any, len(values))
	for index, child := range values {
		projected[index] = projectModelConfigValue(child, key, redact, safe)
	}
	return projected
}

func projectModelMap(values map[string]any, redact, safe bool) map[string]any {
	projected := make(map[string]any, len(values))
	for childKey, child := range values {
		projected[childKey] = projectModelConfigValue(child, childKey, redact, safe)
	}
	return projected
}

func modelConfigSensitiveKey(key string) bool {
	normalized := strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(key))
	for _, marker := range []string{"apikey", "token", "secret", "password", "credential", "authorization"} {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}

func modelConfigSafeStringKey(key string) bool {
	switch strings.ToLower(key) {
	case "id", "name", "api", "baseurl", "oauth", "type", "provider", "model", "text", "image":
		return true
	default:
		return false
	}
}

func modelConfigSafeMapKey(key string) bool {
	switch strings.ToLower(key) {
	case "thinkinglevelmap", "compat", "openrouterrouting", "vercelgatewayrouting", "input":
		return true
	default:
		return false
	}
}
