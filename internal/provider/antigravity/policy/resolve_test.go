package policy

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	agyenv "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/environment"
	agyinventory "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/inventory"
	agyfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/testsupport"
	agytrust "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/trust"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
)

func TestEffectivePolicyTracksSourceAndMembershipDrift(t *testing.T) {
	home, workspace := agyfixture.Profile(t)
	first := resolveFixturePolicy(t, home, workspace)
	if first.Policy == nil || first.Policy.ProfileRevision != agycontract.ProfileRevision || len(first.Policy.Sources) == 0 ||
		first.Approval != "accept-edits:request-review:headless-deny" {
		t.Fatal("normalized policy decisions were not retained")
	}
	if !effectivepolicy.CompareEffectiveConfigs(first, resolveFixturePolicy(t, home, workspace)) {
		t.Fatal("unchanged policy produced a different snapshot")
	}
	agyfixture.WriteSettings(t, home, workspace, "changed-model")
	second := resolveFixturePolicy(t, home, workspace)
	if effectivepolicy.CompareEffectiveConfigs(first, second) || first.Digest == second.Digest {
		t.Fatal("source change was not bound into effective policy")
	}
	if err := os.Mkdir(filepath.Join(workspace, ".agents"), 0o700); err != nil {
		t.Fatal(err)
	}
	third := resolveFixturePolicy(t, home, workspace)
	if effectivepolicy.CompareEffectiveConfigs(second, third) || second.Digest == third.Digest {
		t.Fatal("directory creation was not bound into effective policy")
	}
}

func TestEffectivePolicyRejectsProjectOverridesAndUntrustedWorkspace(t *testing.T) {
	home, workspace := agyfixture.Profile(t)
	project := filepath.Join(home, ".gemini", "config", "projects", "default-cli-project.json")
	agyfixture.Write(t, project, []byte(`{"id":"default-cli-project","name":"CLI Project","projectResources":{},"allowNonWorkspaceAccess":true}`))
	inventory, err := agyinventory.InventorySources(agyinventory.InventoryRequest{Home: home, Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	environment := fixtureProfileEnvironment(t, home)
	if _, err = Resolve(fixtureRuntime(), environment, inventory); !errors.Is(err, agycontract.ErrUnsupportedProfile) {
		t.Fatalf("project override accepted: %v", err)
	}
	if err = agytrust.Validate([]string{home}, workspace); !errors.Is(err, agycontract.ErrUnsupportedProfile) {
		t.Fatalf("unrelated trust root accepted: %v", err)
	}
	if err = agytrust.Validate([]string{filepath.Dir(workspace)}, workspace); err != nil {
		t.Fatalf("canonical ancestor candidate refused before native verification: %v", err)
	}
}

func TestEnvironmentUsesNativeLoginWithoutPersistingAmbientCredentials(t *testing.T) {
	home, workspace := agyfixture.Profile(t)
	const secret = "fixture-secret-not-to-be-persisted"
	values := []string{"HOME=" + home, "PATH=/usr/bin", "GEMINI_API_KEY=" + secret}
	environment, err := agyenv.Prepare(values, false)
	if err != nil {
		t.Fatal(err)
	}
	values[2] = "GEMINI_API_KEY=changed"
	if slices.Contains(environment.Values, "GEMINI_API_KEY="+secret) || slices.Contains(environment.Values, "GEMINI_API_KEY=changed") {
		t.Fatal("ambient credential entered the provider runtime environment")
	}
	if !slices.Contains(environment.Values, "HOME="+home) || !slices.Contains(environment.Values, "PATH=/usr/bin") {
		t.Fatalf("native login environment was not retained: %q", environment.Values)
	}
	inventory, err := agyinventory.InventorySources(agyinventory.InventoryRequest{Home: home, Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	effective, err := Resolve(fixtureRuntime(), environment, inventory)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := controlrecord.MarshalCanonical(effective)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), secret) || strings.Contains(string(encoded), "GEMINI_API_KEY") {
		t.Fatal("credential environment entered persisted policy")
	}
}

func TestEffectivePolicyNormalizesExplicitEmptyToolPermission(t *testing.T) {
	home, workspace := agyfixture.Profile(t)
	settings, err := json.Marshal(map[string]any{
		"model":             "initial-model",
		"trustedWorkspaces": []string{workspace},
		"toolPermission":    "",
	})
	if err != nil {
		t.Fatal(err)
	}
	agyfixture.Write(t, filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"), settings)
	effective := resolveFixturePolicy(t, home, workspace)
	if effective.Approval != "accept-edits:request-review:headless-deny" {
		t.Fatalf("effective approval = %q", effective.Approval)
	}
}
