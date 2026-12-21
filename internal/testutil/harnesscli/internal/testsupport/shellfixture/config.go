package shellfixture

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	fixtureconfig "github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/config"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/hookconfig"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/settings"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/testsupport/configfiles"
)

type Fixture struct {
	Config   settings.HarnessConfig
	Provider fixtureconfig.ProviderConfig
	Raw      []byte
}

func New(t *testing.T, dir string) Fixture {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		t.Fatal(err)
	}
	providerConfig := fixtureconfig.ProviderConfig{Scenario: "success", ArtifactDir: filepath.Join(dir, "artifacts"), LifetimeMS: 100, TaskID: "0123456789abcdef0123456789abcdef", SessionID: "conv-1", Argv: []string{"$(literal)", "value;token"}}
	providerData, err := controlrecord.MarshalCanonical(providerConfig)
	if err != nil {
		t.Fatal(err)
	}
	providerPath := filepath.Join(dir, "provider.json")
	configfiles.Write(t, providerPath, providerData)
	events := filepath.Join(dir, "events")
	config := settings.HarnessConfig{
		SchemaVersion:        1,
		ProviderExecutable:   executable,
		ProviderConfig:       providerPath,
		ProviderConfigSHA256: taskdigest.ComputeSHA256(providerData),
		SupervisorExecutable: filepath.Join(dir, "missing-supervisor"),
		EventsDirectory:      events,
		Environment:          []string{"FIXTURE_LITERAL=$(no-shell)", "PATH=/literal"},
		Hooks:                hookconfig.HookConfig{Mode: hookconfig.HookNormal, DelayMS: 0},
	}
	raw, err := controlrecord.MarshalCanonical(config)
	if err != nil {
		t.Fatal(err)
	}
	return Fixture{Config: config, Provider: providerConfig, Raw: raw}
}
