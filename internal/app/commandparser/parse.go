// Package commandparser binds command syntax to validated user inputs.
package commandparser

import (
	"flag"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/admission"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/alerts"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/capabilities"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/connector"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/filesystem"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/interaction"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/model"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/prune"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/recheck"
	remotelogs "github.com/hishamkaram/delegation-layer/internal/app/commandparser/remote/logs"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/settlement"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/supervisor"
)

// Arguments records parsed flags, including explicit presence and inherited descriptor requests.
type Arguments struct {
	commandinput.Values
	PruneAge       time.Duration
	logOptions     remotelogs.Presence
	RemoteCancelID string
	scheduler.Host
	SupervisorFlags supervisor.Presence
}

func noteControlFlags(fs *flag.FlagSet, a *Arguments) {
	fs.Visit(func(selected *flag.Flag) {
		switch a.Command {
		case "logs":
			a.logOptions.Note(&a.Values, selected.Name)
		case "supervisor":
			a.SupervisorFlags.Note(selected.Name)
		case "scheduler":
			a.Note(selected.Name)
		}
	})
}

func registerCommandFlags(fs *flag.FlagSet, a *Arguments, watch *string) {
	if a.Command == "help" || a.Command == "version" {
		return
	}
	fs.BoolVar(&a.JSON, "json", false, "emit versioned JSON")
	if a.Command == "filesystem" {
		filesystem.Register(fs, &a.Values)
		return
	}
	if a.Command == "settle" {
		settlement.Register(fs, &a.Values)
		return
	}
	if a.Command == "tasks" {
		prune.Register(fs, &a.Values)
		return
	}
	if a.Command == "alerts" {
		alerts.Register(fs, &a.Values)
		return
	}
	if connector.Register(fs, &a.Values, &a.RemoteCancelID) {
		return
	}
	if registerResidentCommandFlags(fs, a) {
		return
	}
	if interaction.Register(fs, &a.Values, watch) {
		return
	}
	if a.Command == "models" {
		model.Register(fs, &a.Values)
		return
	}
	if a.Command == "capabilities" {
		capabilities.Register(fs, &a.Values)
		return
	}
	admission.Register(fs, &a.Values)
}

func registerResidentCommandFlags(fs *flag.FlagSet, a *Arguments) bool {
	switch a.Command {
	case "supervisor":
		supervisor.Register(fs, &a.Values)
		return true
	case "scheduler":
		a.Register(fs, &a.Values)
		return true
	default:
		return false
	}
}

func (a *Arguments) Validate(positional []string, watch string) error {
	if err := a.ValidatePaths(); err != nil {
		return err
	}
	return a.validateCommand(positional, watch)
}

func (a *Arguments) validateCommand(positional []string, watch string) error {
	switch a.Command {
	case "filesystem":
		return filesystem.Validate(a.Values, positional)
	case "context", "resolve", "result", "origin":
		return connector.Validate(&a.Values, positional)
	case "help", "version", "providers", "tui":
		return command.NoPositional(a.Command, positional)
	case "supervisor":
		return a.SupervisorFlags.Validate(a.Values, positional)
	case "scheduler":
		return a.Host.Validate(a.Values, positional)
	case "models":
		return model.Validate(a.Values, positional)
	case "capabilities":
		return capabilities.Validate("capabilities", positional, a.Provider)
	case "preflight", "continue", "dispatch":
		return admission.Validate(&a.Values, positional)
	case "status", "collect", "cancel", "logs", "reply", "steer", "events":
		return interaction.Validate(&a.Values, positional, watch, a.RemoteCancelID, a.logOptions)
	case "recheck":
		return recheck.Validate(&a.Values, positional)
	case "settle":
		return settlement.Validate(&a.Values, positional)
	case "tasks":
		return prune.Validate(a.Values, positional, &a.PruneAge)
	case "alerts":
		return alerts.Validate(a.Values, positional)
	}
	return nil
}
