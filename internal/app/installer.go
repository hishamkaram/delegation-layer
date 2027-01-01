package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/download"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/decision"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/entry"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/presentation"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/rootcontrol"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/services"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/login"
	"github.com/hishamkaram/delegation-layer/internal/installation/notification/probe"
	"github.com/hishamkaram/delegation-layer/internal/installation/policy"
	"github.com/hishamkaram/delegation-layer/internal/installation/release"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	supervisortime "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
)

func (d Dependencies) installer(stderr io.Writer) installationupgrade.Runtime {
	registry := d.storeDependencies().registry()
	return installationupgrade.Runtime{
		Owners:   rootcontrol.Runtime{Registry: registry, Control: d.releaseControl},
		Services: services.Runtime{Registry: registry, Environment: d.Environment},
		Prompt:   decision.Prompt{Input: d.Input, Output: stderr},
		Login:    installationupgrade.Recovery{Arm: login.Arm, Disarm: login.Disarm, Check: login.Check, Hosts: login.Hosts},
	}
}

func (d Dependencies) releaseControl(dir, supervisor string) supervisorcontrol.ControlRuntime {
	d.InitialSupervisorExecutable = filepath.Join(supervisor, "pueue")
	d.RunnerExecutable = filepath.Join(dir, "delegate-run")
	d.SupervisorOptions.ControlOwnerExecutable = d.RunnerExecutable
	return supervisorcontrol.ControlRuntime{Options: supervisorControlOptions(d), Lookup: d.supervisorLookup(), Routing: d.infrastructureRouting()}
}

// NPMUpgrade combines an independently parsed installer handoff with the
// original upgrade command, preserving its task policy and output contract.
func NPMUpgrade(ctx context.Context, a Arguments, handoff []string, d Dependencies, stdout, stderr io.Writer) int {
	pkg, err := ParseArguments(handoff)
	if err != nil || pkg.Command != "upgrade" || pkg.Upgrade.Channel != "npm" || a.Command != "upgrade" || a.Upgrade.Archive != "" || a.Upgrade.Login != "" {
		return presentation.Write(stdout, a.JSON, installationupgrade.Report{}, diagnostic.Handoff.Wrap(activation.ErrConflict))
	}
	u := pkg.Upgrade
	u.Status, u.Continue, u.Ask = a.Upgrade.Status, a.Upgrade.Continue, a.Upgrade.Ask
	u.SetDefault, u.Tasks, u.DiscardOffer = a.Upgrade.SetDefault, a.Upgrade.Tasks, a.Upgrade.DiscardOffer
	a.Upgrade = u
	return installCommand(ctx, a, d, stdout, stderr)
}

func preferenceBin(state activation.State, u commandinput.UpgradeOptions) (string, error) {
	if u.Channel == "npm" && u.InstallDir != "" {
		base, err := activation.Directory()
		if err != nil || u.InstallDir != filepath.Join(base, "npm", "bin") {
			return "", diagnostic.Preference.Wrap(activation.ErrInvalid)
		}
		return u.InstallDir, nil
	}
	current, err := entry.Current(state)
	return current.PreferenceBin(), diagnostic.Selection.Wrap(err)
}

func installCommand(ctx context.Context, a Arguments, d Dependencies, stdout, stderr io.Writer) int {
	report, err := install(ctx, a.Values, d.withCapturedEnvironmentContext(ctx).normalized(), stderr)
	return presentation.Write(stdout, a.JSON, report, err)
}

func install(ctx context.Context, a commandinput.Values, d Dependencies, stderr io.Writer) (installationupgrade.Report, error) {
	state, err := activation.Read()
	if err != nil {
		return installationupgrade.Report{}, err
	}
	u := a.Upgrade
	if u.Status {
		return d.installationStatus(ctx, state, u, stderr)
	}
	bound, cancel := supervisortime.ControlContextWithParent(ctx, supervisorControlOptions(d))
	defer cancel()
	if err = d.invocationSource.ValidateUpgrade(bound); err != nil {
		return installationupgrade.Report{Reason: "outside_invocation_required"}, err
	}
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return installationupgrade.Report{}, diagnostic.Root.Wrap(err)
	}
	if u.DiscardOffer != "" {
		return installationupgrade.DiscardOffer(ctx, u.DiscardOffer)
	}
	if u.SetDefault != "" {
		return savePolicy(ctx, state, u)
	}
	request, err := installationRequest(ctx, root, state, a)
	if err != nil {
		return installationupgrade.Report{}, err
	}
	r := d.installer(stderr)
	if state.Change != nil || request.Archive.Path != "" || request.Continue || request.Login != "" {
		return r.Run(ctx, request)
	}
	switch request.Installation.Channel {
	case "shell":
		return upgradeShell(ctx, r, request, d.PublisherVersion)
	case "npm":
		return installationupgrade.Report{State: "current", Active: d.PublisherVersion}, nil
	default:
		return installationupgrade.Report{Reason: "unmanaged_installation"}, installationupgrade.ErrNoCandidate
	}
}

func upgradeShell(ctx context.Context, r installationupgrade.Runtime, q installationupgrade.Request, version string) (report installationupgrade.Report, resultErr error) {
	archive, cleanup, err := download.Latest(ctx, version)
	defer func() {
		resultErr = report.FinishDownload(resultErr, cleanup())
	}()
	if err != nil {
		return installationupgrade.Report{Reason: "release_download_failed"}, err
	}
	if archive.Path == "" {
		return installationupgrade.Report{State: "current", Active: version}, nil
	}
	q.Archive = archive
	return r.Run(ctx, q)
}

func savePolicy(ctx context.Context, state activation.State, u commandinput.UpgradeOptions) (installationupgrade.Report, error) {
	tasks := policy.Tasks(u.SetDefault)
	bin, err := preferenceBin(state, u)
	if err != nil {
		return installationupgrade.Report{}, err
	}
	err = activation.WithLease(ctx, func(l *activation.Lease) error {
		s := l.Snapshot()
		s.SetPreference(bin, tasks)
		return l.Save(s)
	})
	return installationupgrade.Report{State: "saved", Policy: tasks}, err
}

func installationRequest(ctx context.Context, root string, state activation.State, a commandinput.Values) (installationupgrade.Request, error) {
	u := a.Upgrade
	q := installationupgrade.Request{Root: root, Continue: u.Continue, Login: u.Login, Once: policy.Tasks(u.Tasks), KeepTasks: u.KeepTasks}
	if u.Ask {
		q.Once = policy.Ask
	}
	if u.Archive != "" {
		q.Archive = release.Archive{Path: u.Archive, SHA256: u.SHA256}
		q.Installation = activation.Installation{Bin: u.InstallDir, Source: u.Source, Channel: u.Channel, Node: u.Node}
		return q, nil
	}
	current, err := entry.Current(state)
	if err != nil {
		return q, diagnostic.Selection.Wrap(err)
	}
	q.Installation = current.Installation
	if u.Login != "" {
		if filepath.Base(current.Self) != "delegate" {
			return q, diagnostic.LoginTarget.Wrap(activation.ErrConflict)
		}
		q.LoginTarget = filepath.Dir(current.Self)
		if state.Change != nil && state.Change.Operation == u.Login && q.LoginTarget != state.Change.Target {
			return q, diagnostic.LoginTarget.Wrap(activation.ErrConflict)
		}
		return q, nil
	}
	if state.Change != nil {
		if current.Installation.Bin == "" && current.Self != filepath.Join(state.Change.Installation.Bin, "delegate") {
			return q, diagnostic.Binding.Wrap(activation.ErrConflict)
		}
		return q, nil
	}
	if u.Continue {
		return q, diagnostic.Continue.Wrap(activation.ErrConflict)
	}
	if current.Installation.Channel == "homebrew" {
		q.Archive, err = current.FormulaArchive()
		return q, err
	}
	if current.Installation.Channel == "npm" {
		return q, activateNPM(ctx, current.Installation, q, a.JSON)
	}
	return q, nil
}

func activateNPM(ctx context.Context, i activation.Installation, q installationupgrade.Request, machine bool) error {
	argv, checkErr := probe.Check(ctx, i)
	if checkErr != nil || len(argv) == 0 {
		return checkErr
	}
	argv = append(argv, "--root", q.Root)
	if q.Once != "" {
		argv = append(argv, "--tasks="+string(q.Once))
	}
	if machine {
		argv = append(argv, "--json")
	}
	return diagnostic.PackageLaunch.Wrap(syscall.Exec(argv[0], argv, os.Environ()))
}

func (d Dependencies) installationStatus(ctx context.Context, state activation.State, u commandinput.UpgradeOptions, stderr io.Writer) (installationupgrade.Report, error) {
	if state.Change != nil {
		return d.installer(stderr).Status(ctx, state)
	}
	bin, readErr := preferenceBin(state, u)
	if readErr != nil {
		return installationupgrade.Report{}, readErr
	}
	return installationupgrade.Report{State: "idle", Policy: state.Preference(bin)}, nil
}
