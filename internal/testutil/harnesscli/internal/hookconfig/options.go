package hookconfig

import (
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/reference"
)

const MaxDelay = 10 * time.Second

// HookMode selects one finite, acceptance-only execution perturbation.
type HookMode string

const (
	HookNormal             HookMode = "normal"
	HookStartFailed        HookMode = "start-failed"
	HookWaitFailed         HookMode = "wait-failed"
	HookCaptureFailed      HookMode = "capture-failed"
	HookAbandonBeforeSeal  HookMode = "abandon-before-seal"
	HookStartDelayed       HookMode = "start-delayed"
	HookPublicationDelayed HookMode = "publication-delayed"
)

// HookConfig is the bounded hook portion of provider-fixture.json.
type HookConfig struct {
	Mode        HookMode `json:"mode"`
	DelayMS     int64    `json:"delay_ms"`
	ReleasePath string   `json:"release_path,omitempty"`
}

func (cfg HookConfig) Validate() error {
	if cfg.DelayMS < 0 || cfg.DelayMS > MaxDelay.Milliseconds() {
		return errors.New("supervisor fixture hook delay exceeds the finite bound")
	}
	switch cfg.Mode {
	case HookNormal, HookStartFailed, HookWaitFailed, HookCaptureFailed, HookAbandonBeforeSeal, HookStartDelayed:
	case HookPublicationDelayed:
		if cfg.ReleasePath == "" {
			return errors.New("publication-delayed hook requires an explicit release path")
		}
	default:
		return fmt.Errorf("unsupported supervisor fixture hook mode %q", cfg.Mode)
	}
	if cfg.ReleasePath != "" {
		if err := reference.CleanAbsolute(cfg.ReleasePath); err != nil {
			return err
		}
	}
	return nil
}
