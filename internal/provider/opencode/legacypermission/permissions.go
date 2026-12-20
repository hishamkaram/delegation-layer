package legacypermission

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/legacypermission/ordered"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/legacypermission/worktree"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/nativemode"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

const (
	ReadOnlyAgent       = "delegation-layer-read-only"
	WorkspaceWriteAgent = "delegation-layer-workspace-write"
)

// readOnlyConfigContent is an inline native OpenCode permission configuration.
// The catch-all deny keeps newly added tools disabled until the adapter has an
// explicit read-only decision for them. The effective configuration is also
// inspected immediately before admission and launch, because managed and
// legacy configuration sources can have higher precedence than inline config.
const readOnlyConfigContent = `{"agent":{"delegation-layer-read-only":{"permission":{"*":"deny","read":"allow","grep":"allow","glob":"allow","list":"allow","edit":"deny","bash":"deny","task":"deny","skill":"deny","lsp":"deny","question":"deny","webfetch":"deny","websearch":"deny","external_directory":"deny","doom_loop":"deny"}}},"permission":{"*":"deny","read":"allow","grep":"allow","glob":"allow","list":"allow","edit":"deny","bash":"deny","task":"deny","skill":"deny","lsp":"deny","question":"deny","webfetch":"deny","websearch":"deny","external_directory":"deny","doom_loop":"deny"},"lsp":false,"formatter":false,"compaction":{"auto":false}}`

const (
	readOnlyPolicyFacts       = "read_only"
	workspaceWritePolicyFacts = "workspace_write"
)

type policyFacts struct {
	ReadOnly       bool   `json:"read_only,omitempty"`
	WorkspaceWrite bool   `json:"workspace_write,omitempty"`
	ConfigSHA256   string `json:"config_sha256"`
}

type permissionMap map[string]json.RawMessage

func permissionValue(value string) json.RawMessage {
	// All callers use one of the two fixed OpenCode permission literals. Keeping
	// this construction allocation-free also avoids turning an impossible
	// marshal failure into an ignored error in the policy projector.
	return json.RawMessage(`"` + value + `"`)
}

var readOnlyPermission = permissionMap{
	"*":                  permissionValue("deny"),
	"read":               permissionValue("allow"),
	"grep":               permissionValue("allow"),
	"glob":               permissionValue("allow"),
	"list":               permissionValue("allow"),
	"edit":               permissionValue("deny"),
	"bash":               permissionValue("deny"),
	"task":               permissionValue("deny"),
	"skill":              permissionValue("deny"),
	"lsp":                permissionValue("deny"),
	"question":           permissionValue("deny"),
	"webfetch":           permissionValue("deny"),
	"websearch":          permissionValue("deny"),
	"external_directory": permissionValue("deny"),
	"doom_loop":          permissionValue("deny"),
}

func workspaceWritePermission(workspace string) (permissionMap, error) {
	if !filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace {
		return nil, fmt.Errorf("invalid workspace path for OpenCode permission policy")
	}
	if err := worktree.Validate(workspace); err != nil {
		return nil, err
	}
	root, err := worktree.Root(workspace)
	if err != nil {
		return nil, err
	}
	relative, err := filepath.Rel(root, workspace)
	if err != nil || relative == ".." || len(relative) >= 3 && relative[:3] == ".."+string(filepath.Separator) {
		return nil, fmt.Errorf("invalid workspace relative to OpenCode worktree")
	}
	// OpenCode's native apply_patch checks an allowed source path, but its
	// destination check treats every path in the enclosing Git worktree as an
	// internal path. A nested workspace would therefore allow a move from the
	// selected directory into a sibling (including the delegation state root).
	// Keep workspace-write available for a whole checkout, where both endpoints
	// are inside the caller-selected boundary, and fail closed for nested trees.
	if relative != "." {
		return nil, fmt.Errorf("OpenCode workspace-write requires the Git worktree root to contain patch moves")
	}
	// OpenCode treats `*` and `?` as glob operators in permission keys. A
	// literal workspace name containing either character could therefore widen
	// the allow rule to a sibling directory. Reject glob metacharacters in the
	// relative prefix rather than attempting to escape a provider-owned matcher.
	if strings.ContainsAny(relative, "*?[]{}") {
		return nil, fmt.Errorf("workspace path contains OpenCode permission glob metacharacters")
	}
	editPattern := "**"
	if relative != "." {
		editPattern = filepath.ToSlash(filepath.Join(relative, "**"))
	}
	editRules, err := json.Marshal(map[string]string{"*": "deny", editPattern: "allow"})
	if err != nil {
		return nil, fmt.Errorf("marshal OpenCode edit policy: %w", err)
	}
	return permissionMap{
		"*":                  permissionValue("deny"),
		"read":               permissionValue("allow"),
		"grep":               permissionValue("allow"),
		"glob":               permissionValue("allow"),
		"list":               permissionValue("allow"),
		"edit":               json.RawMessage(editRules),
		"bash":               permissionValue("deny"),
		"task":               permissionValue("deny"),
		"skill":              permissionValue("deny"),
		"lsp":                permissionValue("deny"),
		"question":           permissionValue("deny"),
		"webfetch":           permissionValue("deny"),
		"websearch":          permissionValue("deny"),
		"external_directory": permissionValue("deny"),
		"doom_loop":          permissionValue("deny"),
	}, nil
}

func workspaceWriteConfigContent(workspace string) (string, error) {
	permissions, err := workspaceWritePermission(workspace)
	if err != nil {
		return "", err
	}
	type agentConfig struct {
		Permission permissionMap `json:"permission"`
	}
	content := struct {
		Agent      map[string]agentConfig `json:"agent"`
		Permission permissionMap          `json:"permission"`
		LSP        bool                   `json:"lsp"`
		Formatter  bool                   `json:"formatter"`
		Compaction struct {
			Auto bool `json:"auto"`
		} `json:"compaction"`
	}{
		Agent:      map[string]agentConfig{WorkspaceWriteAgent: {Permission: permissions}},
		Permission: permissions,
		LSP:        false,
		Formatter:  false,
		Compaction: struct {
			Auto bool `json:"auto"`
		}{Auto: false},
	}
	encoded, err := json.Marshal(content)
	if err != nil {
		return "", fmt.Errorf("marshal OpenCode workspace policy: %w", err)
	}
	return string(encoded), nil
}

type effectiveConfig struct {
	Agent      map[string]effectiveAgent  `json:"agent"`
	Mode       map[string]json.RawMessage `json:"mode"`
	Permission json.RawMessage            `json:"permission"`
	MCP        map[string]json.RawMessage `json:"mcp"`
	LSP        json.RawMessage            `json:"lsp"`
	Formatter  json.RawMessage            `json:"formatter"`
	Compaction json.RawMessage            `json:"compaction"`
}

type effectiveAgent struct {
	Disable    *bool           `json:"disable"`
	Mode       string          `json:"mode"`
	Permission json.RawMessage `json:"permission"`
}

// ProjectReadOnly accepts the debug config JSON only when every
// permission decision relevant to this adapter is still the compiled
// read-only policy. It returns a fixed nonsecret fact instead of persisting
// the user's complete OpenCode configuration.
func ProjectReadOnly(native []byte) (json.RawMessage, error) {
	return projectPolicyConfig(native, ReadOnlyAgent, readOnlyPermission, readOnlyPolicyFacts, "read-only")
}

// ProjectWorkspaceWrite accepts only the exact native permission
// binding emitted by workspaceWriteConfigContent. The explicit
// external_directory denial is the native containment boundary for writes.
func ProjectWorkspaceWrite(native []byte, workspace string) (json.RawMessage, error) {
	permissions, err := workspaceWritePermission(workspace)
	if err != nil {
		return nil, err
	}
	return projectPolicyConfig(native, WorkspaceWriteAgent, permissions, workspaceWritePolicyFacts, "workspace-write")
}

func projectPolicyConfig(native []byte, agentName string, want permissionMap, facts string, mode string) (json.RawMessage, error) {
	if err := controlrecord.ValidateJSONStructure(native); err != nil {
		return nil, err
	}
	var config effectiveConfig
	if err := json.Unmarshal(native, &config); err != nil {
		return nil, err
	}
	if err := validateProjectedPolicy(config, agentName, want, mode); err != nil {
		return nil, err
	}
	configSHA256, digestErr := ordered.Digest(native)
	if digestErr != nil {
		return nil, digestErr
	}
	projected, factsErr := policyFactsForMode(facts, configSHA256, mode)
	if factsErr != nil {
		return nil, factsErr
	}
	encoded, err := controlrecord.MarshalCanonical(projected)
	if err != nil {
		return nil, fmt.Errorf("marshal OpenCode %s policy facts: %w", mode, err)
	}
	return encoded, nil
}

func validateProjectedPolicy(config effectiveConfig, agentName string, want permissionMap, mode string) error {
	if !ordered.Matches(config.Permission, want, mode) {
		return fmt.Errorf("effective OpenCode global permissions differ from %s policy", mode)
	}
	agent, ok := config.Agent[agentName]
	if !ok || !ordered.Matches(agent.Permission, want, mode) {
		return fmt.Errorf("effective OpenCode agent permissions differ from %s policy", mode)
	}
	if agent.Disable != nil && *agent.Disable {
		return fmt.Errorf("effective OpenCode %s agent is disabled", mode)
	}
	if agent.Mode != "" && agent.Mode != "all" && agent.Mode != "primary" {
		return fmt.Errorf("effective OpenCode %s agent mode is not primary", mode)
	}
	if _, overridden := config.Mode[agentName]; overridden {
		return fmt.Errorf("effective OpenCode legacy mode overrides %s policy", mode)
	}
	if err := rejectEnabledMCP(config.MCP); err != nil {
		return err
	}
	if !jsonFalse(config.LSP) || !jsonFalse(config.Formatter) || !jsonObjectBoolFalse(config.Compaction, "auto") {
		return fmt.Errorf("effective OpenCode lsp, formatter, or compaction configuration differs from %s policy", mode)
	}
	return nil
}

func policyFactsForMode(facts, configSHA256, mode string) (policyFacts, error) {
	projected := policyFacts{ConfigSHA256: configSHA256}
	switch facts {
	case readOnlyPolicyFacts:
		projected.ReadOnly = true
	case workspaceWritePolicyFacts:
		projected.WorkspaceWrite = true
	default:
		return policyFacts{}, fmt.Errorf("invalid OpenCode %s policy fact kind", mode)
	}
	return projected, nil
}

// rejectEnabledMCP closes a command-execution path that OpenCode evaluates
// before tool permissions. `--pure` disables external plugins but does not
// disable configured local or remote MCP servers; an enabled local server can
// therefore spawn its own command outside the adapter's tool boundary.
func rejectEnabledMCP(servers map[string]json.RawMessage) error {
	for name, raw := range servers {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(raw, &object); err != nil || object == nil {
			return fmt.Errorf("effective OpenCode MCP server %q has an invalid configuration", name)
		}
		enabledRaw, exists := object["enabled"]
		if exists {
			var enabled bool
			if err := json.Unmarshal(enabledRaw, &enabled); err != nil {
				return fmt.Errorf("effective OpenCode MCP server %q has an invalid enabled setting", name)
			}
			if !enabled {
				continue
			}
		}
		return fmt.Errorf("effective OpenCode MCP server %q is enabled", name)
	}
	return nil
}

func ValidateReadOnly(native json.RawMessage) (string, error) {
	return validatePolicyFacts(native, readOnlyPolicyFacts, "read-only")
}

func ValidateWorkspaceWrite(native json.RawMessage) (string, error) {
	return validatePolicyFacts(native, workspaceWritePolicyFacts, "workspace-write")
}

func validatePolicyFacts(native json.RawMessage, expected, mode string) (string, error) {
	if err := controlrecord.ValidateJSONStructure(native); err != nil {
		return "", fmt.Errorf("invalid OpenCode %s policy facts: %w", mode, err)
	}
	var facts policyFacts
	if err := controlrecord.DecodeStrict(native, &facts); err != nil {
		return "", fmt.Errorf("invalid OpenCode %s policy facts: %w", mode, err)
	}
	if err := taskdigest.ValidateSHA256(facts.ConfigSHA256); err != nil {
		return "", fmt.Errorf("invalid OpenCode %s policy config digest: %w", mode, err)
	}
	switch expected {
	case readOnlyPolicyFacts:
		if !facts.ReadOnly || facts.WorkspaceWrite {
			return "", fmt.Errorf("invalid OpenCode %s policy facts", mode)
		}
	case workspaceWritePolicyFacts:
		if !facts.WorkspaceWrite || facts.ReadOnly {
			return "", fmt.Errorf("invalid OpenCode %s policy facts", mode)
		}
	default:
		return "", fmt.Errorf("invalid OpenCode %s policy fact kind", mode)
	}
	return facts.ConfigSHA256, nil
}

func Environment(values []string, mode, workspace string) ([]string, error) {
	result := slices.Clone(values)
	switch mode {
	case config.ModeReadOnly:
		// Project config can contain legacy mode entries that are merged after
		// inline config. Disable that source and verify the resulting effective
		// policy with `debug config` before the provider is admitted or launched.
		var err error
		result, err = withDelegationConfigHome(result)
		if err != nil {
			return nil, err
		}
		result = append(result,
			"OPENCODE_CONFIG_CONTENT="+readOnlyConfigContent,
			"OPENCODE_DISABLE_PROJECT_CONFIG=1",
		)
	case config.ModeWorkspaceWrite:
		// Workspace-write uses path-specific native edit rules in addition to
		// external-directory denial. Disable project config so a managed or
		// repository policy cannot silently widen this boundary. Disable global
		// and system Git configuration as well: OpenCode asks Git for its
		// enclosing worktree, so an ambient core.worktree override must not
		// disagree with the boundary calculated above.
		content, err := workspaceWriteConfigContent(workspace)
		if err != nil {
			return nil, err
		}
		result, err = withDelegationConfigHome(result)
		if err != nil {
			return nil, err
		}
		result = append(result,
			"OPENCODE_CONFIG_CONTENT="+content,
			"OPENCODE_DISABLE_PROJECT_CONFIG=1",
			"GIT_CONFIG_NOSYSTEM=1",
			"GIT_CONFIG_GLOBAL=/dev/null",
		)
	}
	slices.Sort(result)
	return result, nil
}

func withDelegationConfigHome(values []string) ([]string, error) {
	home := environmentValue(values, "HOME")
	if home == "" {
		return nil, fmt.Errorf("%w: invalid HOME", nativemode.ErrUnsupportedProfile)
	}
	configHome, err := ConfigHome(home, environmentValue(values, "XDG_CONFIG_HOME"))
	if err != nil {
		return nil, err
	}
	return replaceEnvironmentValue(values, "XDG_CONFIG_HOME", configHome), nil
}

func environmentValue(values []string, key string) string {
	prefix := key + "="
	for _, value := range values {
		if strings.HasPrefix(value, prefix) {
			return strings.TrimPrefix(value, prefix)
		}
	}
	return ""
}

func replaceEnvironmentValue(values []string, key, value string) []string {
	prefix := key + "="
	result := make([]string, 0, len(values)+1)
	for _, entry := range values {
		if strings.HasPrefix(entry, prefix) {
			continue
		}
		result = append(result, entry)
	}
	return append(result, prefix+value)
}

func ConfigHome(home, xdgConfigHome string) (string, error) {
	base := xdgConfigHome
	if base == "" {
		base = filepath.Join(home, ".config")
	}
	base = filepath.Clean(base)
	path := base
	if filepath.Base(base) != "delegation-layer-opencode" {
		path = filepath.Join(base, "delegation-layer-opencode")
	}
	path, err := config.CanonicalizePath(path)
	if err != nil {
		return "", fmt.Errorf("%w: invalid isolated config home", nativemode.ErrUnsupportedProfile)
	}
	return path, nil
}

func jsonFalse(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("false"))
}

func jsonObjectBoolFalse(raw json.RawMessage, key string) bool {
	if len(raw) == 0 {
		return false
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return false
	}
	return jsonFalse(object[key])
}
