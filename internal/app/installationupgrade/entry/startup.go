package entry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/notification/probe"
	"github.com/hishamkaram/delegation-layer/internal/installation/policy"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

const updateReady = "A newer Delegate release is ready. Run delegate upgrade to use it. Unless you chose otherwise, that cancels running tasks; add --tasks=wait to let them finish."

// Active is limited to entrypoints that can start new local work. Reading
// evidence, answering a running provider and stopping work remain passive.
func Active(a commandinput.Values) bool {
	switch a.Command {
	case "dispatch", "continue", "tui":
		return true
	case "scheduler":
		return a.SchedulerAction == "serve" || a.SchedulerAction == "run"
	case "gateway":
		return a.Gateway.Action == "serve" || a.Gateway.Action == "connect" || a.Gateway.ServiceAction == "start"
	case "schedule":
		return a.ScheduleAction == "create" || a.ScheduleAction == "resume"
	default:
		return false
	}
}

// KeepsTasks names the start that opens a screen on existing work. The person
// did not ask for an update there, so it must not stop a task for one.
func KeepsTasks(a commandinput.Values) bool { return a.Command == "tui" }

// FirstInstallOptions lets tasks of another installation finish before the
// first managed release takes over, when the start must keep tasks. It replaces
// only cancellation: a person who chose to wait, be asked or decide keeps that.
func FirstInstallOptions(state activation.State, bin string, keepTasks bool) []string {
	if !keepTasks || state.Preference(bin) != policy.Cancel {
		return nil
	}
	return []string{"--tasks=" + string(policy.Wait)}
}

// Startup routes a formula launcher or a managed installation. Skipped
// package hooks are recovered on ordinary use. The launcher's own process
// remains the sole owner of the command being handed off. With keepTasks, the
// selected release runs and a newer package is only mentioned.
func (s Selection) Startup(ctx context.Context, state activation.State, root string, keepTasks bool) (string, error) {
	i := s.Installation
	if i.Bin == "" {
		return "", nil
	}
	c := state.ForRoot(root)
	if c.Paused() {
		return "", diagnostic.Pending.Wrap(activation.ErrConflict)
	}
	exe := filepath.Join(i.Bin, "delegate")
	fresh, err := s.adopt(ctx, state, root, exe)
	if err != nil {
		return "", err
	}
	if state.Change == nil && (fresh || !keepTasks) {
		if err = s.tryUpdate(ctx, state, root, fresh, keepTasks); err != nil {
			return "", err
		}
	}
	actual, err := verifiedexec.LocatePath(exe)
	if err != nil {
		return "", diagnostic.Launch.Wrap(err)
	}
	if actual != s.Self {
		return actual, nil
	}
	if keepTasks && !state.Change.Started() {
		return "", s.mentionUpdate(ctx)
	}
	return "", nil
}

// adopt binds root to the installed release. Without one it reports a fresh
// formula, unless the first release already waits for a decision: then there is
// nothing to run yet.
func (s Selection) adopt(ctx context.Context, state activation.State, root, exe string) (fresh bool, err error) {
	_, err = os.Lstat(exe)
	if s.Formula && errors.Is(err, os.ErrNotExist) {
		if state.Change != nil {
			return true, diagnostic.Pending.Wrap(activation.ErrConflict)
		}
		return true, nil
	}
	if err != nil {
		return false, diagnostic.Launch.Wrap(err)
	}
	return false, diagnostic.Register.Wrap(s.Register(ctx, state, root))
}

// Only the selected release calls it. A launcher that hands over stays silent,
// so the person reads the line once.
func (s Selection) mentionUpdate(ctx context.Context) error {
	args, err := probe.Check(ctx, s.Installation)
	if err != nil {
		return continueWithSelected(err)
	}
	if len(args) != 0 {
		_, err = fmt.Fprintln(os.Stderr, updateReady)
	}
	return err
}

func continueWithSelected(cause error) error {
	if _, err := fmt.Fprintln(os.Stderr, diagnostic.Summary(cause, diagnostic.PackageExit), "Continuing with the selected release. Run delegate upgrade --status to inspect it."); err != nil {
		return errors.Join(cause, err)
	}
	return nil
}

func (s Selection) tryUpdate(ctx context.Context, state activation.State, root string, fresh, keepTasks bool) error {
	err := s.apply(ctx, state, root, fresh, keepTasks)
	if err == nil || fresh || !s.canContinue(root) {
		return err
	}
	return continueWithSelected(err)
}

// A missing package or a rejected update cannot take a healthy managed
// installation offline. A durable pause or incomplete selection still wins.
func (s Selection) canContinue(root string) bool {
	state, err := activation.Read()
	if err != nil || state.Change.Started() {
		return false
	}
	b, ok := state.Binding(root)
	if !ok || b != s.Installation {
		return false
	}
	selected, err := selector.Inspect(b)
	return err == nil && selected.Previous != "" && len(selected.Loose) == 0
}

func (s Selection) apply(ctx context.Context, state activation.State, root string, fresh, keepTasks bool) error {
	i := s.Installation
	var argv []string
	if fresh {
		archive, err := s.FormulaArchive()
		if err != nil {
			return err
		}
		argv = []string{s.Self, "upgrade", "--channel", "homebrew", "--archive", archive.Path, "--archive-sha256", archive.SHA256, "--source", i.Source, "--install-dir", i.Bin}
		argv = append(argv, FirstInstallOptions(state, i.Bin, keepTasks)...)
	} else {
		args, err := probe.Check(ctx, i)
		if err != nil || len(args) == 0 {
			return err
		}
		argv = args
	}
	// The invoking command may have stdin of its own. Automatic checks never
	// consume its input. Explicit upgrade --ask owns any interactive choice.
	cmd := exec.Command(argv[0], append(argv[1:], "--root", root)...)
	cmd.Dir = "/"
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	if exit, exited := errors.AsType[*exec.ExitError](err); exited && exit != nil {
		return diagnostic.PackageExit.Wrap(err)
	}
	return diagnostic.PackageLaunch.Wrap(err)
}
