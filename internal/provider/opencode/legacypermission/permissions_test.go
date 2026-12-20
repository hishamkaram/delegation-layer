package legacypermission

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/legacypermission/ordered"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/legacypermission/worktree"
	ocfixture "github.com/hishamkaram/delegation-layer/internal/provider/opencode/testsupport"
)

type inlinePermissionConfig struct {
	Agent map[string]struct {
		Permission permissionMap `json:"permission"`
	} `json:"agent"`
	Permission permissionMap   `json:"permission"`
	LSP        json.RawMessage `json:"lsp"`
	Formatter  json.RawMessage `json:"formatter"`
}

func TestReadOnlyEnvironmentInstallsNativePermissionOverrides(t *testing.T) {
	home := ocfixture.CanonicalPath(t, "/tmp/home")
	values, err := Environment([]string{"PATH=/bin", "HOME=" + home}, config.ModeReadOnly, ocfixture.CanonicalPath(t, "/workspace"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.IsSorted(values) {
		t.Fatalf("environment is not canonical: %q", values)
	}
	if !slices.Contains(values, "OPENCODE_DISABLE_PROJECT_CONFIG=1") {
		t.Fatal("read-only environment did not disable project configuration")
	}
	if !slices.Contains(values, "XDG_CONFIG_HOME="+filepath.Join(home, ".config/delegation-layer-opencode")) {
		t.Fatalf("read-only environment did not isolate OpenCode config: %q", values)
	}
	config := inlineConfig(t, values)
	if !jsonFalse(config.LSP) || !jsonFalse(config.Formatter) {
		t.Fatal("read-only config unexpectedly enabled native services")
	}
	assertPermissionStrings(t, config.Permission, []string{"*", "edit", "bash", "task", "external_directory"}, "deny")
	assertPermissionStrings(t, config.Permission, []string{"read", "grep", "glob", "list"}, "allow")
	agent, ok := config.Agent[ReadOnlyAgent]
	if !ok {
		t.Fatalf("read-only agent config is missing: %+v", config.Agent)
	}
	assertPermissionStrings(t, agent.Permission, []string{"*", "edit", "bash", "task", "external_directory"}, "deny")
}

func TestReadOnlyPolicyProjectionAcceptsCompiledEffectiveConfig(t *testing.T) {
	facts, err := ProjectReadOnly([]byte(readOnlyConfigContent))
	if err != nil {
		t.Fatalf("facts=%q err=%v", facts, err)
	}
	if _, err := ValidateReadOnly(facts); err != nil {
		t.Fatalf("projected facts failed validation: %v", err)
	}
}

func TestReadOnlyPolicyProjectionRejectsOverrides(t *testing.T) {
	if _, err := ProjectReadOnly([]byte(readOnlyConfigContent)); err != nil {
		t.Fatalf("valid baseline was refused: %v", err)
	}
	for _, testCase := range []struct {
		name      string
		json      string
		wantError string
	}{
		{
			name:      "agent edit allow",
			json:      strings.Replace(readOnlyConfigContent, `"edit":"deny"`, `"edit":"allow"`, 1),
			wantError: "agent permissions differ",
		},
		{
			name:      "legacy mode override",
			json:      strings.TrimSuffix(readOnlyConfigContent, "}") + `,"mode":{"delegation-layer-read-only":{"permission":{"edit":"allow"}}}}`,
			wantError: "legacy mode overrides",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := ProjectReadOnly([]byte(testCase.json)); err == nil || !strings.Contains(err.Error(), testCase.wantError) {
				t.Fatalf("permission override error=%v, want %q", err, testCase.wantError)
			}
		})
	}
}

func TestPolicyProjectionRejectsAgentFallbackModes(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		before string
		after  string
	}{
		{
			name:   "disabled agent",
			before: `"delegation-layer-read-only":{"permission":`,
			after:  `"delegation-layer-read-only":{"disable":true,"permission":`,
		},
		{
			name:   "subagent mode",
			before: `"delegation-layer-read-only":{"permission":`,
			after:  `"delegation-layer-read-only":{"mode":"subagent","permission":`,
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			mutated := strings.Replace(readOnlyConfigContent, testCase.before, testCase.after, 1)
			if mutated == readOnlyConfigContent {
				t.Fatal("test fixture was not mutated")
			}
			if _, err := ProjectReadOnly([]byte(mutated)); err == nil {
				t.Fatal("unsafe agent fallback configuration was accepted")
			}
		})
	}
}

func TestPolicyProjectionRejectsAutomaticCompaction(t *testing.T) {
	mutated := strings.Replace(readOnlyConfigContent, `"auto":false`, `"auto":true`, 1)
	if _, err := ProjectReadOnly([]byte(mutated)); err == nil {
		t.Fatal("automatic compaction was accepted")
	}
}

func TestWorkspaceEnvironmentInstallsNativeContainmentPolicy(t *testing.T) {
	home := ocfixture.CanonicalPath(t, "/tmp/home")
	workspace := testWorkspace(t)
	values, err := Environment([]string{"PATH=/bin", "HOME=" + home}, config.ModeWorkspaceWrite, workspace)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.IsSorted(values) {
		t.Fatalf("environment is not canonical: %q", values)
	}
	if !slices.Contains(values, "OPENCODE_DISABLE_PROJECT_CONFIG=1") {
		t.Fatal("workspace-write environment did not disable project configuration")
	}
	if !slices.Contains(values, "XDG_CONFIG_HOME="+filepath.Join(home, ".config/delegation-layer-opencode")) {
		t.Fatalf("workspace-write environment did not isolate OpenCode config: %q", values)
	}
	config := inlineConfig(t, values)
	permissions, err := workspaceWritePermission(workspace)
	if err != nil {
		t.Fatal(err)
	}
	if !ordered.Equal(config.Permission, permissions) {
		t.Fatalf("global workspace-write permissions=%v", config.Permission)
	}
	agent, ok := config.Agent[WorkspaceWriteAgent]
	if !ok || !ordered.Equal(agent.Permission, permissions) {
		t.Fatalf("workspace-write agent permissions=%v", config.Agent)
	}
	if !jsonFalse(config.LSP) || !jsonFalse(config.Formatter) {
		t.Fatal("workspace-write config enabled native services")
	}
	if !slices.Contains(values, "GIT_CONFIG_NOSYSTEM=1") || !slices.Contains(values, "GIT_CONFIG_GLOBAL=/dev/null") {
		t.Fatal("workspace-write environment did not isolate global Git boundary settings")
	}
}

func TestWorkspaceWritePolicyProjectionAcceptsCompiledEffectiveConfig(t *testing.T) {
	workspace := testWorkspace(t)
	content, err := workspaceWriteConfigContent(workspace)
	if err != nil {
		t.Fatal(err)
	}
	facts, err := ProjectWorkspaceWrite([]byte(content), workspace)
	if err != nil {
		t.Fatalf("facts=%q err=%v", facts, err)
	}
	if _, err := ValidateWorkspaceWrite(facts); err != nil {
		t.Fatalf("projected facts failed validation: %v", err)
	}
}

func TestOpenCodePolicyProjectionPreservesTopLevelPermissionOrder(t *testing.T) {
	permission := `{"read":"allow","grep":"allow","glob":"allow","list":"allow","*":"deny","edit":"deny","bash":"deny","task":"deny","skill":"deny","lsp":"deny","question":"deny","webfetch":"deny","websearch":"deny","external_directory":"deny","doom_loop":"deny"}`
	native := `{"agent":{"delegation-layer-read-only":{"permission":` + permission + `}},"permission":` + permission + `,"lsp":false,"formatter":false,"compaction":{"auto":false}}`
	if _, err := ProjectReadOnly([]byte(native)); err == nil {
		t.Fatal("reordered top-level permission rules were accepted")
	}
}

func TestWorkspaceWritePolicyProjectionRejectsWidening(t *testing.T) {
	workspace := testWorkspace(t)
	content, err := workspaceWriteConfigContent(workspace)
	if err != nil {
		t.Fatal(err)
	}
	widened := strings.Replace(content, `"external_directory":"deny"`, `"external_directory":"allow"`, 2)
	if _, err := ProjectWorkspaceWrite([]byte(widened), workspace); err == nil {
		t.Fatal("workspace-write external-directory widening was accepted")
	}
}

func TestWorkspaceWritePermissionAllowsGitWorktreeRoot(t *testing.T) {
	root, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ocfixture.WriteGitConfig(t, root, "[core]\n\trepositoryformatversion = 0\n")
	permissions, err := workspaceWritePermission(root)
	if err != nil {
		t.Fatal(err)
	}
	var editRules map[string]string
	if err := json.Unmarshal(permissions["edit"], &editRules); err != nil {
		t.Fatalf("edit permission is not a path rule: %v", err)
	}
	if editRules["*"] != "deny" || editRules["**"] != "allow" {
		t.Fatalf("edit rules=%v", editRules)
	}
	if len(editRules) != 2 {
		t.Fatalf("unexpected edit rules=%v", editRules)
	}
}

func TestWorkspaceWritePermissionRejectsConfiguredGitWorktreeMismatch(t *testing.T) {
	checkout, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	configuredWorktree, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ocfixture.WriteGitConfig(t, checkout, "[core]\n\trepositoryformatversion = 0\n\tworktree = "+configuredWorktree+"\n")
	resolved, err := worktree.Root(checkout)
	if err != nil {
		t.Fatal(err)
	}
	if resolved != configuredWorktree {
		t.Fatalf("resolved worktree=%q want=%q", resolved, configuredWorktree)
	}
	if _, err := workspaceWritePermission(checkout); err == nil {
		t.Fatal("workspace with a mismatched configured Git worktree was accepted")
	}
}

func TestWorkspaceWritePermissionRejectsGitConfigIncludes(t *testing.T) {
	checkout, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ocfixture.WriteGitConfig(t, checkout, "[core]\n\trepositoryformatversion = 0\n")
	configPath := filepath.Join(checkout, ".git", "config")
	file, err := os.OpenFile(configPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := file.WriteString("\n[include]\n\tpath = included-config\n")
	closeErr := file.Close()
	if writeErr != nil {
		t.Fatal(writeErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	if _, err := workspaceWritePermission(checkout); err == nil {
		t.Fatal("Git config include was accepted")
	}
}

func TestWorkspaceWritePermissionRejectsNestedGitWorkspace(t *testing.T) {
	root, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ocfixture.WriteGitConfig(t, root, "[core]\n\trepositoryformatversion = 0\n")
	workspace := filepath.Join(root, "work")
	other := filepath.Join(root, "other")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := workspaceWritePermission(workspace); err == nil {
		t.Fatal("nested Git workspace-write profile was accepted")
	}
}

func TestWorkspaceWritePolicyProjectionRejectsDifferentWorkspace(t *testing.T) {
	workspace, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ocfixture.WriteGitConfig(t, workspace, "[core]\n\trepositoryformatversion = 0\n")
	content, err := workspaceWriteConfigContent(workspace)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(workspace, "other")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ProjectWorkspaceWrite([]byte(content), other); err == nil {
		t.Fatal("workspace policy for a different directory was accepted")
	}
}

func TestWorkspaceWritePermissionRejectsSymlink(t *testing.T) {
	workspace := testWorkspace(t)
	target := filepath.Join(t.TempDir(), "outside")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(workspace, "linked")); err != nil {
		t.Fatal(err)
	}
	if _, err := workspaceWritePermission(workspace); err == nil {
		t.Fatal("workspace symlink was accepted")
	}
}

func TestWorkspaceWritePermissionRejectsGlobMetacharacters(t *testing.T) {
	root, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ocfixture.WriteGitConfig(t, root, "[core]\n\trepositoryformatversion = 0\n")
	workspace := filepath.Join(root, "work*")
	if err := os.Mkdir(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := workspaceWritePermission(workspace); err == nil {
		t.Fatal("workspace glob metacharacter was accepted")
	}
}

func TestPolicyProjectionRejectsEnabledMCP(t *testing.T) {
	if _, err := ProjectReadOnly([]byte(readOnlyConfigContent)); err != nil {
		t.Fatalf("valid baseline was refused: %v", err)
	}
	withMCP := strings.TrimSuffix(readOnlyConfigContent, "}") + `,"mcp":{"local":{"type":"local","command":["unsafe-helper"]}}}`
	if _, err := ProjectReadOnly([]byte(withMCP)); err == nil || !strings.Contains(err.Error(), `MCP server "local" is enabled`) {
		t.Fatalf("enabled MCP server error=%v, want enabled-server rejection", err)
	}
}

func TestPolicyProjectionAllowsExplicitlyDisabledMCP(t *testing.T) {
	base := strings.TrimSuffix(readOnlyConfigContent, "}") + `,"mcp":{"local":{"type":"local","command":["helper"],"enabled":false}}}`
	if _, err := ProjectReadOnly([]byte(base)); err != nil {
		t.Fatalf("disabled MCP server was rejected: %v", err)
	}
}

func permissionString(t *testing.T, permissions permissionMap, key string) string {
	t.Helper()
	var value string
	if err := json.Unmarshal(permissions[key], &value); err != nil {
		t.Fatalf("permission[%q] is not a string: %v", key, err)
	}
	return value
}

func inlineConfig(t *testing.T, values []string) inlinePermissionConfig {
	t.Helper()
	var found string
	for _, value := range values {
		if strings.HasPrefix(value, "OPENCODE_CONFIG_CONTENT=") {
			found = strings.TrimPrefix(value, "OPENCODE_CONFIG_CONTENT=")
		}
	}
	if found == "" {
		t.Fatal("environment did not provide inline permission config")
	}
	var config inlinePermissionConfig
	if decodeErr := json.Unmarshal([]byte(found), &config); decodeErr != nil {
		t.Fatalf("inline config is not JSON: %v", decodeErr)
	}
	return config
}

func assertPermissionStrings(t *testing.T, permissions permissionMap, keys []string, want string) {
	t.Helper()
	for _, key := range keys {
		if got := permissionString(t, permissions, key); got != want {
			t.Fatalf("permission[%q]=%q want=%q", key, got, want)
		}
	}
}

func testWorkspace(t *testing.T) string {
	t.Helper()
	// Keep this workspace in the configured temporary area so the permission
	// tests exercise the selected boundary rather than an ambient parent
	// repository or a read-only user home.
	path, err := os.MkdirTemp(os.TempDir(), "delegation-layer-opencode-workspace-")
	if err != nil {
		t.Fatalf("create temporary OpenCode workspace: %v", err)
	}
	if markerErr := os.Mkdir(filepath.Join(path, ".git"), 0o700); markerErr != nil {
		t.Fatalf("create temporary OpenCode Git marker: %v", markerErr)
	}
	t.Cleanup(func() {
		if removeErr := os.RemoveAll(path); removeErr != nil {
			t.Errorf("remove temporary OpenCode workspace: %v", removeErr)
		}
	})
	workspace, err := config.CanonicalizePath(path)
	if err != nil {
		t.Fatal(err)
	}
	return workspace
}
