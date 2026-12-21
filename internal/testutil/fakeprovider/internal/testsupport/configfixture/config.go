package configfixture

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	fixtureconfig "github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/config"
)

func New(dir, scenario string) fixtureconfig.ProviderConfig {
	return fixtureconfig.ProviderConfig{Scenario: scenario, ArtifactDir: filepath.Clean(dir), LifetimeMS: 100, TaskID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", SessionID: "conv-1", Argv: []string{"--literal", "value"}}
}

func Write(t *testing.T, dir string, cfg fixtureconfig.ProviderConfig) string {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(cfg)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "provider-fixture.json")
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
