// Package login owns only the temporary, per-operation recovery job. The
// installation coordinator decides whether a saved operation can proceed.
package login

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/installation/login/internal/session"
	"github.com/hishamkaram/delegation-layer/internal/installation/sessionjob"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/launchctl"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

type job struct {
	directory string
	name      string
	data      []byte
	wants     string
}

func Check(ctx context.Context, target string) error {
	runner := filepath.Join(target, "delegate-run")
	switch runtime.GOOS {
	case "darwin":
		return launchctl.NewNativeLauncher(runner, os.Geteuid()).Available(ctx)
	case "linux":
		_, err := session.Current(ctx, runner)
		return err
	default:
		return errors.ErrUnsupported
	}
}

func Arm(ctx context.Context, op, target string) error {
	definition, err := recovery(runtime.GOOS, op, target)
	if err != nil {
		return err
	}
	if _, err = verifiedexec.LocatePath(filepath.Join(target, "delegate")); err != nil {
		return err
	}
	return definition.update(ctx, true)
}

func Disarm(ctx context.Context, op, target string) error {
	definition, err := recovery(runtime.GOOS, op, target)
	if err != nil {
		return err
	}
	// Never boot out the recovery job executing this very command.
	// It exits on return, and its definition cannot start on the next login.
	return definition.update(ctx, false)
}

func recovery(platform, op, target string) (job, error) {
	if _, err := infraupgrade.ParseUpgradeOperationID(op); err != nil {
		return job{}, err
	}
	if !filepath.IsAbs(target) || target != filepath.Clean(target) || !utf8.ValidString(target) || strings.IndexFunc(target, unicode.IsControl) >= 0 {
		return job{}, os.ErrInvalid
	}
	label := "org.delegation-layer.recover." + strings.TrimPrefix(op, "upgrade-v1:")
	executable := filepath.Join(target, "delegate")
	switch platform {
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return job{}, err
		}
		data, err := sessionjob.Agent(label, []string{executable, "upgrade", "--recover-login", op})
		return job{directory: filepath.Join(home, "Library", "LaunchAgents"), name: label + ".plist", data: data}, err
	case "linux":
		config, err := os.UserConfigDir()
		if err != nil {
			return job{}, err
		}
		program := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$").Replace(executable)
		unit := "[Unit]\nDescription=Resume interrupted Delegate upgrade\nPartOf=graphical-session.target\n[Service]\nType=exec\nKillMode=process\nSendSIGKILL=no\nTimeoutStopSec=infinity\nRestart=no\nUMask=0077\nExecStart=\"" + program + "\" upgrade --recover-login " + op + "\n"
		return job{directory: filepath.Join(config, "systemd", "user"), name: label + ".service", data: []byte(unit), wants: "graphical-session.target.wants"}, nil
	default:
		return job{}, errors.ErrUnsupported
	}
}

// Hosts returns a launcher for a single recovery invocation. It never
// installs a permanent service. The OS owns the foreground host lifetime.
func Hosts(op string) func(context.Context, string, []string) error {
	return hosts(op, runtime.GOOS, session.Current, sessionjob.StartSession)
}

func hosts(
	op, platform string,
	current func(context.Context, string) (string, error),
	submit func(context.Context, string, []string) error,
) func(context.Context, string, []string) error {
	// Resolve only when a manual launch is needed. A seat change must not
	// redirect later hosts, even after an ambiguous first lookup. Each
	// launched host checks this identity in Bind before serving.
	var selectLogin sync.Once
	var id string
	var lookupErr error
	return func(ctx context.Context, executable string, args []string) error {
		if _, err := infraupgrade.ParseUpgradeOperationID(op); err != nil {
			return err
		}
		runner := filepath.Join(filepath.Dir(executable), "delegate-run")
		if platform == "linux" {
			selectLogin.Do(func() { id, lookupErr = current(ctx, runner) })
			if lookupErr != nil {
				return lookupErr
			}
			args = session.Arguments(id, args)
		}
		return submit(ctx, runner, append([]string{executable}, args...))
	}
}
