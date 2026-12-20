package selection

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	bindingrecovery "github.com/hishamkaram/delegation-layer/internal/supervisor/binding/recovery"
	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	installrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// ResolveInitialConfig selects the explicit configuration, else the launch
// scope's DELEGATE_PUEUE_CONFIG value. It never reads the process environment.
func ResolveInitialConfig(selection supervisorconfig.AdmissionSelection) (string, error) {
	path := selection.ConfigPath
	if path == "" {
		path = selection.EnvironmentConfigPath
	}
	if path == "" {
		return "", nil
	}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", queueprotocol.ErrConfiguration
	}
	return path, nil
}

func AdmissionUsesPrivateSupervisor(selection supervisorconfig.AdmissionSelection, root string) (bool, error) {
	if selection.SavedSupervisor != nil {
		return supervisorroot.IsPrivateConfig(root, selection.SavedSupervisor.ConfigPath), nil
	}
	configPath, err := ResolveInitialConfig(selection)
	if err != nil {
		return false, err
	}
	if configPath != "" && supervisorroot.IsPrivateConfig(root, configPath) {
		return false, fmt.Errorf("%w: explicit supervisor config collides with the private state-rooted supervisor", queueprotocol.ErrConfiguration)
	}
	return configPath == "", nil
}

func ResolveAdmissionRunner(argument, ownership string, runtime supervisorconfig.AdmissionOptions) (string, error) {
	if ownership == taskmeta.RunnerOwnershipManaged {
		argument = ""
	} else if argument == "" {
		return "", task.ErrEvidenceFault
	}
	return installrunner.ResolveRunner(argument, runtime.RunnerExecutable)
}

func AdmissionQueueRepairRunner(selection supervisorconfig.AdmissionSelection, runtime supervisorconfig.AdmissionOptions, taskRunner string) (string, error) {
	if RequestedRunnerOwnership(selection) == taskmeta.RunnerOwnershipManaged {
		return taskRunner, nil
	}
	runner, err := installrunner.ResolveRunner("", runtime.RunnerExecutable)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return runner, nil
}

func AdmissionSupervisorExecutablePair(selection supervisorconfig.AdmissionSelection, root string, runtime supervisorconfig.AdmissionOptions) (string, string, error) {
	if selection.ContinuationSource != (infrabinding.SavedBindingSource{}) {
		client, daemon, found, err := publishedContinuationSupervisorPair(root, runtime.Lookup())
		if err != nil || found {
			return client, daemon, err
		}
	}
	if selection.SavedSupervisor != nil {
		return bindingrecovery.ResolveRecoveryPrivateSupervisorExecutables(root, *selection.SavedSupervisor, runtime.Lookup())
	}
	return installation.ResolvePrivateSupervisorExecutables(runtime.Lookup())
}

// The published generation owns the recovery candidate.
// Its recorded installation paths remain preferred, and missing
// paths use canonical discovery. Selection grants no native launch authority.
func publishedContinuationSupervisorPair(root string, lookup installation.ExecutableLookup) (string, string, bool, error) {
	published, found, err := bindingrecord.Read(root)
	if err != nil || !found {
		return "", "", found, err
	}
	client, daemon, err := bindingrecovery.ResolveRecoveryPrivateSupervisorExecutables(root, published, lookup)
	return client, daemon, true, err
}
