package settings

import (
	"encoding/json"
	"strings"
)

func projectSettingsValue(value any, key string) any {
	if settingsSensitiveKey(key) {
		return map[string]any{"configured": value != nil, "type": settingsValueType(value)}
	}
	switch typed := value.(type) {
	case map[string]any:
		projected := make(map[string]any, len(typed))
		for childKey, childValue := range typed {
			projected[childKey] = projectSettingsValue(childValue, childKey)
		}
		return projected
	case []any:
		projected := make([]any, len(typed))
		for index, childValue := range typed {
			projected[index] = projectSettingsValue(childValue, key)
		}
		return projected
	default:
		return value
	}
}

func settingsSensitiveKey(key string) bool {
	normalized := strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(key))
	for _, marker := range []string{"apikey", "accesskey", "token", "secret", "password", "credential", "authorization", "cookie", "headers", "env"} {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}

func settingsValueType(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case json.Number, float64:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return "value"
	}
}
