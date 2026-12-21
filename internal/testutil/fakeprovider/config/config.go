package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/session"

	"golang.org/x/sys/unix"
)

const (
	maxProviderLifetime = 60 * time.Second
	maxGeneratedBytes   = 64 << 20
	maxArgvEntries      = 32
	maxArgvStringBytes  = 4096
)

// ProviderConfig is the strict, acceptance-only configuration for cmd/provider.
// Argv is recorded as inert data and is never passed to another executable.
type ProviderConfig struct {
	Scenario        string   `json:"scenario"`
	ArtifactDir     string   `json:"artifact_dir"`
	LifetimeMS      int64    `json:"lifetime_ms"`
	TaskID          string   `json:"task_id"`
	SessionID       string   `json:"session_id"`
	Argv            []string `json:"argv"`
	Answer          string   `json:"answer,omitempty"`
	StdoutBytes     int64    `json:"stdout_bytes,omitempty"`
	StderrBytes     int64    `json:"stderr_bytes,omitempty"`
	RendezvousPath  string   `json:"rendezvous_path,omitempty"`
	ChildLifetimeMS int64    `json:"child_lifetime_ms,omitempty"`
}

// Parse strictly parses one public fixture configuration from
// already-read bytes. Callers that authenticate a file by digest can parse
// the exact bytes they authenticated without reopening the path.
func Parse(data []byte) (ProviderConfig, error) {
	if int64(len(data)) > controlrecord.MaxControlRecordSize {
		return ProviderConfig{}, errors.New("provider config exceeds maximum size")
	}
	return parseProviderConfig(data, false)
}

// Load reads the bounded configuration. Only the fixed child entrypoint may allow child-only scenarios.
func Load(path string, allowChild bool) (ProviderConfig, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return ProviderConfig{}, errors.New("provider config path must be clean and absolute")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return ProviderConfig{}, fmt.Errorf("opening provider config: %w", err)
	}
	info, statErr := f.Stat()
	if statErr != nil {
		return ProviderConfig{}, errors.Join(statErr, f.Close())
	}
	if !info.Mode().IsRegular() {
		return ProviderConfig{}, errors.Join(errors.New("provider config must be a regular file"), f.Close())
	}
	data, readErr := boundedio.ReadBounded(f, controlrecord.MaxControlRecordSize)
	closeErr := f.Close()
	if err = errors.Join(readErr, closeErr); err != nil {
		return ProviderConfig{}, err
	}
	return parseProviderConfig(data, allowChild)
}

func parseProviderConfig(data []byte, allowChild bool) (ProviderConfig, error) {
	var cfg ProviderConfig
	if err := controlrecord.DecodeStrict(data, &cfg); err != nil {
		return ProviderConfig{}, fmt.Errorf("decoding provider config: %w", err)
	}
	if err := validateProviderConfig(cfg, allowChild); err != nil {
		return ProviderConfig{}, err
	}
	return cfg, nil
}

func validateProviderConfig(cfg ProviderConfig, allowChild bool) error {
	if err := validateScenario(cfg.Scenario, allowChild); err != nil {
		return err
	}
	if err := validateProviderIdentity(cfg); err != nil {
		return err
	}
	if err := validateProviderArgv(cfg.Argv); err != nil {
		return err
	}
	return validateProviderBounds(cfg)
}

func validateScenario(scenario string, allowChild bool) error {
	switch scenario {
	case "success", "large", "empty", "diagnostic", "malformed", "truncated", "nonzero", "late_session", "hold", "parent_exit":
		return nil
	case "child":
		if allowChild {
			return nil
		}
	}
	return fmt.Errorf("unsupported provider scenario %q", scenario)
}

func validateProviderIdentity(cfg ProviderConfig) error {
	if !filepath.IsAbs(cfg.ArtifactDir) || filepath.Clean(cfg.ArtifactDir) != cfg.ArtifactDir {
		return errors.New("provider artifact_dir must be clean and absolute")
	}
	if cfg.LifetimeMS <= 0 || cfg.LifetimeMS > maxProviderLifetime.Milliseconds() {
		return errors.New("provider lifetime_ms must be positive and at most 60000")
	}
	if err := recordid.ValidateTaskID(cfg.TaskID); err != nil {
		return err
	}
	if !session.ValidID(cfg.SessionID) {
		return errors.New("provider session_id is invalid")
	}
	return nil
}

func validateProviderArgv(argv []string) error {
	if argv == nil || len(argv) > maxArgvEntries {
		return errors.New("provider argv must be a bounded literal array")
	}
	for _, arg := range argv {
		if len(arg) > maxArgvStringBytes || strings.ContainsRune(arg, '\x00') {
			return errors.New("provider argv contains an invalid literal")
		}
	}
	return nil
}

func validateProviderBounds(cfg ProviderConfig) error {
	if cfg.StdoutBytes < 0 || cfg.StdoutBytes > maxGeneratedBytes || cfg.StderrBytes < 0 || cfg.StderrBytes > maxGeneratedBytes {
		return errors.New("provider generated output exceeds the finite bound")
	}
	if cfg.RendezvousPath != "" && (!filepath.IsAbs(cfg.RendezvousPath) || filepath.Clean(cfg.RendezvousPath) != cfg.RendezvousPath) {
		return errors.New("provider rendezvous_path must be clean and absolute")
	}
	if cfg.ChildLifetimeMS < 0 || cfg.ChildLifetimeMS > maxProviderLifetime.Milliseconds() {
		return errors.New("provider child_lifetime_ms exceeds the finite bound")
	}
	return nil
}
