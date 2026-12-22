package supervisor

import (
	"errors"
	"flag"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

type Presence struct {
	supervisorPueueConfigSet        bool
	supervisorRunnerSet             bool
	supervisorCompleteUpgradeSet    bool
	supervisorAbandonUpgradeSet     bool
	supervisorUpgradePredecessorSet bool
	supervisorRuntimeRestartSet     bool
}

func (a Presence) PredecessorExplicit() bool { return a.supervisorUpgradePredecessorSet }

func (a *Presence) Note(name string) {
	switch name {
	case "pueue-config":
		a.supervisorPueueConfigSet = true
	case "runner":
		a.supervisorRunnerSet = true
	case "runtime-restart":
		a.supervisorRuntimeRestartSet = true
	case "upgrade-predecessor":
		a.supervisorUpgradePredecessorSet = true
	case "abandon-upgrade":
		a.supervisorAbandonUpgradeSet = true
	case "complete-upgrade":
		a.supervisorCompleteUpgradeSet = true
	}
}

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	switch a.SupervisorAction {
	case "restart":
		fs.StringVar(&a.SupervisorFromStartup, "from-startup", "", "exact original startup token from status --runtime-restart")
	case "status":
		fs.StringVar(&a.SupervisorUpgradePredecessor, "upgrade-predecessor", "", "observe the exact upgrade predecessor without advancing its operation")
		fs.BoolVar(&a.SupervisorRuntimeRestart, "runtime-restart", false, "observe dated daemon Wait custody for an explicit restart")
	case "ensure-owner":
		fs.BoolVar(&a.SupervisorPrepareUpgrade, "prepare-upgrade", false, "drain this root before installing an upgrade")
		fs.Func("abandon-upgrade", "release this exact preparation before installation is authorized", func(op string) error {
			if a.SupervisorAbandonUpgrade != "" {
				return errors.New("--abandon-upgrade accepts exactly one operation")
			}
			if _, err := infraupgrade.ParseUpgradeOperationID(op); err != nil {
				return errors.New("--abandon-upgrade requires a canonical upgrade operation ID")
			}
			a.SupervisorAbandonUpgrade = op
			return nil
		})
		fs.StringVar(&a.SupervisorCompleteUpgrade, "complete-upgrade", "", "complete this exact prepared upgrade operation")
		fs.BoolVar(&a.SupervisorRefreshOwner, "refresh-owner", false, "explicitly refresh the authenticated installed helper before v5 contact")
	}
}

func (flags Presence) Validate(a commandinput.Values, positional []string) error {
	if a.SupervisorAction != "status" && a.SupervisorAction != "migrate" && a.SupervisorAction != "stop-owner" && a.SupervisorAction != "ensure-owner" && a.SupervisorAction != "restart" {
		return errors.New("supervisor requires status, migrate, restart, ensure-owner or stop-owner")
	}
	if flags.supervisorPueueConfigSet || flags.supervisorRunnerSet {
		return errors.New("supervisor does not accept --pueue-config or --runner")
	}
	if err := flags.validateSelection(a); err != nil {
		return err
	}

	if err := flags.validateUpgrade(a); err != nil {
		return err
	}
	return command.NoPositional("supervisor", positional)
}

func (flags Presence) validateUpgrade(a commandinput.Values) error {
	if flags.supervisorAbandonUpgradeSet || a.SupervisorAbandonUpgrade != "" {
		if a.SupervisorPrepareUpgrade || a.SupervisorRefreshOwner || flags.supervisorCompleteUpgradeSet || a.SupervisorCompleteUpgrade != "" {
			return errors.New("--abandon-upgrade cannot prepare, complete or refresh an owner")
		}
		if _, err := infraupgrade.ParseUpgradeOperationID(a.SupervisorAbandonUpgrade); err != nil {
			return errors.New("--abandon-upgrade requires a canonical upgrade operation ID")
		}
	}
	if a.SupervisorPrepareUpgrade && a.SupervisorCompleteUpgrade != "" {
		return errors.New("--prepare-upgrade and --complete-upgrade are mutually exclusive")
	}
	if flags.supervisorCompleteUpgradeSet || a.SupervisorCompleteUpgrade != "" {
		if _, err := infraupgrade.ParseUpgradeOperationID(a.SupervisorCompleteUpgrade); err != nil {
			return errors.New("--complete-upgrade requires a canonical upgrade operation ID")
		}
	}
	return nil
}

func (flags Presence) validateSelection(a commandinput.Values) error {
	if flags.PredecessorExplicit() || a.SupervisorUpgradePredecessor != "" {
		if a.SupervisorAction != "status" || a.SupervisorRuntimeRestart || flags.supervisorRuntimeRestartSet {
			return errors.New("--upgrade-predecessor requires supervisor status without --runtime-restart")
		}
		if _, err := infraupgrade.ParseUpgradeOperationID(a.SupervisorUpgradePredecessor); err != nil {
			return errors.New("--upgrade-predecessor requires a canonical upgrade operation ID")
		}
	}
	if a.SupervisorAction == "restart" {
		if _, err := infrarestart.ParseRuntimeRestartReference(a.SupervisorFromStartup); err != nil {
			return errors.New("supervisor restart requires a canonical --from-startup token from status --runtime-restart")
		}
	}
	return nil
}
