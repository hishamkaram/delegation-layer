package hookaction

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/hookconfig"
)

const hookCapturePrefix = 4096

var (
	errWaitHook    = errors.New("supervisor wait hook failure")
	errCaptureHook = errors.New("supervisor capture hook failure")
)

func Bind(cfg hookconfig.HookConfig, event func(string), fault func(error), waitHook func(hookconfig.HookConfig) error) execution.Hooks {
	hooks := execution.Hooks{Event: event}
	switch cfg.Mode {
	case hookconfig.HookStartFailed:
		hooks.Start = startFailed
	case hookconfig.HookWaitFailed:
		hooks.Wait = waitFailed
	case hookconfig.HookCaptureFailed:
		hooks.Capture = captureFailed
	case hookconfig.HookStartDelayed:
		hooks.Start = func(cmd *exec.Cmd) error {
			if err := waitHook(cfg); err != nil {
				return err
			}
			return cmd.Start()
		}
	case hookconfig.HookPublicationDelayed:
		hooks.Event = func(name string) {
			event(name)
			if name == "published" {
				if err := waitHook(cfg); err != nil {
					fault(err)
				}
			}
		}
	case hookconfig.HookNormal, hookconfig.HookAbandonBeforeSeal:
	}
	return hooks
}

func startFailed(cmd *exec.Cmd) error {
	cmd.Path = filepath.Join(filepath.Dir(cmd.Path), ".provider-fixture-provider-absent")
	return cmd.Start()
}

func waitFailed(cmd *exec.Cmd) error {
	return errors.Join(cmd.Wait(), errWaitHook)
}

func captureFailed(_ string, dst io.Writer, src io.Reader) error {
	_, copyErr := io.Copy(dst, io.LimitReader(src, hookCapturePrefix))
	return errors.Join(copyErr, errCaptureHook)
}

func Wait(cfg hookconfig.HookConfig) error {
	if cfg.DelayMS == 0 && cfg.ReleasePath == "" {
		return nil
	}
	if cfg.ReleasePath == "" {
		deadline := time.Now().Add(time.Duration(cfg.DelayMS) * time.Millisecond)
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		<-timer.C
		return nil
	}
	delay := time.Duration(cfg.DelayMS) * time.Millisecond
	if delay == 0 {
		delay = hookconfig.MaxDelay
	}
	deadline := time.Now().Add(delay)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(cfg.ReleasePath); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil
		}
		timer := time.NewTimer(remaining)
		select {
		case <-timer.C:
			return nil
		case <-ticker.C:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
	}
}
