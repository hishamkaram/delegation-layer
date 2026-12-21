package ordered

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func Equal(got, want map[string]json.RawMessage) bool {
	if len(got) != len(want) {
		return false
	}
	for key, value := range want {
		gotValue, err := canonicalJSON(got[key])
		wantValue, wantErr := canonicalJSON(value)
		if err != nil || wantErr != nil || !bytes.Equal(gotValue, wantValue) {
			return false
		}
	}
	return true
}

func Matches(got json.RawMessage, want map[string]json.RawMessage, mode string) bool {
	value, err := parseOrderedJSON(got)
	if err != nil || value.kind != orderedJSONObject {
		return false
	}
	keys := expectedPermissionOrder(mode, want)
	if len(value.fields) != len(keys) || len(keys) != len(want) {
		return false
	}
	for index, field := range value.fields {
		if field.key != keys[index] {
			return false
		}
		actual, actualErr := field.value.encode()
		expected, expectedErr := canonicalJSON(want[field.key])
		if actualErr != nil || expectedErr != nil || !bytes.Equal(actual, expected) {
			return false
		}
	}
	return true
}

func expectedPermissionOrder(mode string, want map[string]json.RawMessage) []string {
	if mode == config.ModeReadOnly {
		return []string{
			"*", "read", "grep", "glob", "list", "edit", "bash", "task",
			"skill", "lsp", "question", "webfetch", "websearch", "external_directory", "doom_loop",
		}
	}
	keys := make([]string, 0, len(want))
	for key := range want {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func canonicalJSON(raw json.RawMessage) ([]byte, error) {
	value, err := parseOrderedJSON(raw)
	if err != nil {
		return nil, err
	}
	return value.encode()
}

// Digest binds the effective native policy without persisting
// provider credentials. Sensitive values are replaced by type markers while
// keys, shapes, nonsecret settings, and path choices remain part of the
// digest. This lets a fresh debug-config projection detect policy drift while
// keeping the inspection receipt nonsecret.
func Digest(native []byte) (string, error) {
	if err := controlrecord.ValidateJSONStructure(native); err != nil {
		return "", err
	}
	value, err := parseOrderedJSON(native)
	if err != nil {
		return "", fmt.Errorf("decode OpenCode effective configuration: %w", err)
	}
	projected := projectOpenCodeJSON(value, "", false)
	encoded, err := projected.encode()
	if err != nil {
		return "", fmt.Errorf("marshal OpenCode effective configuration projection: %w", err)
	}
	return taskdigest.ComputeSHA256(encoded), nil
}

// projectOpenCodeJSON redacts sensitive values while retaining the ordering of
// permission-rule objects. OpenCode evaluates overlapping rules in declaration
// order (the last matching rule wins), so sorting those objects would turn a
// policy change into the same digest and could admit a widened or narrowed
// workspace boundary. Ordinary configuration objects are sorted for stable
// digests when their JSON key order is semantically irrelevant.
func projectOpenCodeJSON(value orderedJSON, key string, permissionRules bool) orderedJSON {
	if sensitiveOpenCodeKey(key) {
		return orderedJSON{
			kind: orderedJSONObject,
			fields: []orderedJSONField{{key: "redacted", value: orderedJSON{
				kind:   orderedJSONScalar,
				scalar: []byte(strconv.Quote(orderedJSONValueType(value))),
			}}},
		}
	}
	switch value.kind {
	case orderedJSONObject:
		projected := make([]orderedJSONField, 0, len(value.fields))
		for _, field := range value.fields {
			projected = append(projected, orderedJSONField{
				key:   field.key,
				value: projectOpenCodeJSON(field.value, field.key, key == "permission"),
			})
		}
		if !permissionRules {
			sort.Slice(projected, func(left, right int) bool {
				return projected[left].key < projected[right].key
			})
		}
		return orderedJSON{kind: orderedJSONObject, fields: projected}
	case orderedJSONArray:
		projected := make([]orderedJSON, len(value.items))
		for index, childValue := range value.items {
			projected[index] = projectOpenCodeJSON(childValue, "", false)
		}
		return orderedJSON{kind: orderedJSONArray, items: projected}
	default:
		return value
	}
}

func sensitiveOpenCodeKey(key string) bool {
	switch strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "-", ""), "_", "")) {
	case "key", "apikey", "token", "secret", "password", "credential", "authorization", "cookie", "headers", "env":
		return true
	default:
		return false
	}
}

func orderedJSONValueType(value orderedJSON) string {
	switch value.kind {
	case orderedJSONScalar:
		if bytes.Equal(value.scalar, []byte("null")) {
			return "null"
		}
		if len(value.scalar) > 0 && value.scalar[0] == '"' {
			return "string"
		}
		if bytes.Equal(value.scalar, []byte("true")) || bytes.Equal(value.scalar, []byte("false")) {
			return "bool"
		}
		return "number"
	case orderedJSONArray:
		return "array"
	case orderedJSONObject:
		return "object"
	default:
		return "unknown"
	}
}
