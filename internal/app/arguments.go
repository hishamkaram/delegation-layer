// Package app composes public commands with durable task and supervisor APIs.
package app

import (
	"time"

	schedulerargs "github.com/hishamkaram/delegation-layer/internal/app/commandparser/scheduler"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
)

// Arguments keeps runtime authority private to the application.
type Arguments struct {
	commandinput.Values
	pruneAge              time.Duration
	remoteBinding         *taskremote.RemoteBinding
	remoteCancelID        string
	schedulerRetentionAge time.Duration
	workspaceBinding      *taskworkspace.WorkspaceBinding
	teamTarget            *taskteam.TeamTarget
	teamContext           *taskteam.TeamContext

	// savedSupervisor is populated only by the continuation command after the
	// predecessor binding has been loaded and validated. It never comes from
	// public argv; continuation admission must reuse that exact authority.
	savedSupervisor *supervisorref.SupervisorRef
	// runnerOwnership is set only when continuation reuses recorded ownership.
	// A public --runner value remains custom even when it matches a managed path.
	runnerOwnership string
	// generatedTaskID is allocated by continue after its successor has passed
	// compatibility validation. It is never populated from public argv.
	generatedTaskID      string
	schedulerHostReadFD  int
	schedulerHostWriteFD int
	schedulerResident    bool
	modelBinding         *taskconnector.ConnectorContext
	connectorOrigin      *taskorigin.GatewayOrigin
	connectorBinding     *taskconnector.ConnectorContext
	connectorOutput      connectorview.Policy
}

func ParseArguments(argv []string) (Arguments, error) {
	return executionArguments(commandparser.ParseArguments(argv))
}

func CommandDefaults(path []string) (Arguments, error) {
	return executionArguments(commandparser.CommandDefaults(path))
}

func executionArguments(p commandparser.Arguments, err error) (Arguments, error) {
	if err != nil {
		return Arguments{}, err
	}
	var a Arguments
	a.acceptInputs(p)
	return a, nil
}

func (a *Arguments) acceptInputs(p commandparser.Arguments) {
	a.Values = p.Values
	a.pruneAge = p.PruneAge
	a.schedulerRetentionAge = p.SchedulerRetentionAge
	a.schedulerResident = p.SchedulerResident
	a.schedulerHostReadFD = p.SchedulerHostReadFD
	a.schedulerHostWriteFD = p.SchedulerHostWriteFD
	a.remoteCancelID = p.RemoteCancelID
}

func (a *Arguments) validate(positional []string, watch string) error {
	p := commandparser.Arguments{Values: a.Values, PruneAge: a.pruneAge, Host: schedulerargs.Host{SchedulerRetentionAge: a.schedulerRetentionAge, SchedulerResident: a.schedulerResident, SchedulerHostReadFD: a.schedulerHostReadFD, SchedulerHostWriteFD: a.schedulerHostWriteFD}, RemoteCancelID: a.remoteCancelID}
	err := p.Validate(positional, watch)
	a.acceptInputs(p)
	return err
}
