package interaction

import (
	"errors"
	"flag"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/connector"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/interaction/message"
	remotelogs "github.com/hishamkaram/delegation-layer/internal/app/commandparser/remote/logs"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/route"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func Register(fs *flag.FlagSet, a *commandinput.Values, watch *string) bool {
	if a.Command == "collect" || a.Command == "events" {
		fs.StringVar(watch, "watch", "0s", "finite observation bound")
	}
	if message.Register(fs, a) {
		return true
	}
	if a.Command == "events" {
		fs.Uint64Var(&a.After, "after", 0, "last observed event sequence")
		return true
	}
	return false
}

func Validate(a *commandinput.Values, positional []string, watch string, remoteCancelID string, logOptions remotelogs.Presence) error {
	if err := validateInteractionConnectorGuards(a, remoteCancelID); err != nil {
		return err
	}
	if err := validateTaskCommand(a, positional, watch); err != nil {
		return err
	}
	if a.Connector.ExpectedRoot != "" && strings.HasPrefix(a.TaskID, "remote:") {
		return errors.New("connector guards require a local task ID")
	}
	if a.Connector.IncludeExecutionAssurance && strings.HasPrefix(a.TaskID, "remote:") {
		return errors.New("execution assurance diagnostic requires a local task ID")
	}
	if a.Connector.ObserveOnly && a.Connector.ExpectedRoot == "" {
		return errors.New("observe-only status requires the complete immutable connector guards; use task-read status for a local task")
	}
	if err := message.Validate(*a); err != nil {
		return err
	}
	return logOptions.Validate(*a)
}

func validateInteractionConnectorGuards(a *commandinput.Values, remoteCancelID string) error {
	if a.Command == "cancel" || a.Command == "status" || a.Command == "collect" || a.Connector.HasGuards() {
		if remoteCancelID != "" {
			if err := recordid.ValidateTaskID(remoteCancelID); err != nil {
				return err
			}
		}
		if err := connector.Validate(a, nil); err != nil {
			return err
		}
	}
	return nil
}

func validateTaskCommand(a *commandinput.Values, positional []string, watch string) error {
	if len(positional) != 1 {
		return errors.New("exactly one task ID is required")
	}
	a.TaskID = positional[0]
	if err := route.ValidateTaskID(a.TaskID); err != nil {
		return err
	}
	parsed, err := time.ParseDuration(watch)
	if err != nil || parsed < 0 {
		return errors.New("watch must be a finite nonnegative duration")
	}
	a.Watch = parsed
	return nil
}
