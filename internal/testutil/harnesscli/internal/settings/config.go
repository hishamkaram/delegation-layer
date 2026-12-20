package settings

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/environment"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/hookconfig"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/reference"
)

const (
	FileName = "provider-fixture.json"

	MaxBytes = controlrecord.MaxControlRecordSize
)

// HarnessConfig is the strict sibling configuration consumed by acceptance
// wrappers. It carries only fixed, harness-owned paths and literal values.
type HarnessConfig struct {
	SchemaVersion        int                   `json:"schema_version"`
	ProviderExecutable   string                `json:"provider_executable"`
	ProviderConfig       string                `json:"provider_config"`
	ProviderConfigSHA256 string                `json:"provider_config_sha256"`
	SupervisorExecutable string                `json:"supervisor_executable"`
	EventsDirectory      string                `json:"events_directory"`
	Environment          []string              `json:"environment"`
	Hooks                hookconfig.HookConfig `json:"hooks"`
}

type Loaded struct {
	Config HarnessConfig
	Raw    []byte
}

func Load(path string) (Loaded, error) {
	data, err := reference.ReadSettings(path, MaxBytes)
	if err != nil {
		return Loaded{}, err
	}
	var cfg HarnessConfig
	if err = controlrecord.DecodeStrict(data, &cfg); err != nil {
		return Loaded{}, fmt.Errorf("decoding supervisor fixture config: %w", err)
	}
	if err = Validate(cfg); err != nil {
		return Loaded{}, err
	}
	return Loaded{Config: cfg, Raw: data}, nil
}

func Validate(cfg HarnessConfig) error {
	if cfg.SchemaVersion != 1 {
		return fmt.Errorf("unsupported supervisor fixture schema version %d", cfg.SchemaVersion)
	}
	for _, path := range []string{cfg.ProviderExecutable, cfg.ProviderConfig, cfg.SupervisorExecutable} {
		if err := reference.CleanAbsolute(path); err != nil {
			return err
		}
	}
	if err := reference.ValidateEventsDirectory(cfg.EventsDirectory); err != nil {
		return err
	}
	if err := taskdigest.ValidateSHA256(cfg.ProviderConfigSHA256); err != nil {
		return err
	}
	if err := environment.Validate(cfg.Environment); err != nil {
		return err
	}
	return cfg.Hooks.Validate()
}
