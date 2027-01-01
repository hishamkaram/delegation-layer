package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/entry"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/interrupt"
	"github.com/hishamkaram/delegation-layer/internal/installation/login"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
	tuiattach "github.com/hishamkaram/delegation-layer/internal/tui/attach"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

// errNotInstalled refuses new work by the temporary copy that npm runs before
// its first installation. That copy is deleted when it exits.
var errNotInstalled = errors.New("this temporary copy of Delegate cannot run tasks")

func routeInstallation(a app.Arguments, args []string) error {
	if !entry.Active(a.Values) || containedInvocation() {
		return nil
	}
	state, err := activation.Read()
	if err != nil {
		return err
	}
	current, err := entry.Current(state)
	if err != nil || current.Installation.Bin == "" {
		return err
	}
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return diagnostic.Root.Wrap(err)
	}
	if state.ForRoot(root).Paused() && (a.Command == "scheduler" || a.Command == "gateway") {
		return nil
	}
	target, err := current.Startup(context.Background(), state, root, entry.KeepsTasks(a.Values))
	if err != nil || target == "" {
		return err
	}
	return diagnostic.Launch.Wrap(syscall.Exec(target, append([]string{target}, args...), os.Environ()))
}

func containedInvocation() bool {
	i := infrastructurehost.CaptureInvocation(context.Background())
	_, nested := i.Origin()
	return nested || i.Err() != nil
}

// The verified temporary CLI parses the original invocation before adopting
// any legacy root. Passive commands do not need a managed release.
func bootstrapNPM(args []string, stdout, stderr io.Writer) int {
	if len(args) < 7 || args[6] != "--" {
		return 2
	}
	original := args[7:]
	d := app.Dependencies{PublisherVersion: version, Input: os.Stdin}
	a, err := app.ParseArguments(original)
	if err == nil && a.OwnsTerminal() && a.Command == "attach" {
		return tuiattach.Launch(a, d, func(string) error { return errNotInstalled }, os.Stdin, stdout, stderr)
	}
	if err != nil || (a.Command != "upgrade" && !entry.Active(a.Values)) {
		return app.Run(original, stdout, stderr, d)
	}
	handoff := npmHandoff(args)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if a.Command == "upgrade" {
		return app.NPMUpgrade(ctx, a, handoff, d, stdout, stderr)
	}
	state, err := activation.Read()
	if err != nil {
		if _, writeErr := fmt.Fprintln(stderr, diagnostic.Summary(err, diagnostic.StateRead)); writeErr != nil {
			return 1
		}
		return 1
	}
	handoff = firstInstall(state, handoff, args[1], a)
	d.Input = nil
	if code := app.RunContext(ctx, handoff, stderr, stderr, d); code != 0 {
		return code
	}
	stop()
	exe := filepath.Join(args[1], "delegate")
	if err = syscall.Exec(exe, append([]string{exe}, original...), os.Environ()); err != nil {
		if _, writeErr := fmt.Fprintln(stderr, "Could not start the selected npm release. Check delegate upgrade --status."); writeErr != nil {
			return 1
		}
		return 1
	}
	return 0
}

func npmHandoff(args []string) []string {
	return []string{"upgrade", "--install-dir", args[1], "--source", args[2], "--node", args[3], "--archive", args[4], "--archive-sha256", args[5], "--channel", "npm"}
}

// firstInstall completes the handoff to bin for the command that caused it.
func firstInstall(state activation.State, handoff []string, bin string, a app.Arguments) []string {
	if a.Root != "" {
		handoff = append(handoff, "--root", a.Root)
	}
	return append(handoff, entry.FirstInstallOptions(state, bin, entry.KeepsTasks(a.Values))...)
}

func boundHost(args []string, stdout, stderr io.Writer) int {
	if len(args) < 5 || args[3] != "--" {
		return 2
	}
	a, err := app.ParseArguments(args[4:])
	if err != nil || !sessionService(a) {
		return 2
	}
	self, err := os.Executable()
	if err != nil {
		return sessionError(stderr, diagnostic.Selection)
	}
	exe, err := verifiedexec.LocatePath(self)
	if err != nil {
		return sessionError(stderr, diagnostic.Launch)
	}
	runner := filepath.Join(filepath.Dir(exe), "delegate-run")
	ctx, stop := interrupt.Notify(context.Background())
	defer stop()
	code := 1
	err = login.Bind(ctx, runner, args[2], func(session context.Context) error {
		code = app.RunContext(session, args[4:], stdout, stderr, app.Dependencies{PublisherVersion: version, Input: os.Stdin})
		return nil
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		return sessionError(stderr, diagnostic.LoginCheck)
	}
	return code
}

func sessionError(stderr io.Writer, code diagnostic.Code) int {
	if _, err := fmt.Fprintln(stderr, "Delegate login host stopped.", code, code.Message()); err != nil {
		return 1
	}
	return 1
}

func sessionService(a app.Arguments) bool {
	return a.Command == "scheduler" && a.SchedulerAction == "serve" || a.Command == "gateway" && a.Gateway.Action == "serve"
}
