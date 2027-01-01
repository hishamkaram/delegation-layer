package connector

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/connector/contextargs"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/connector/guards"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/connector/origin"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/connector/resolution"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/connector/result"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func Validate(a *commandinput.Values, positional []string) error {
	if len(a.Connector.ExpectedProject) > controlrecord.MaxControlRecordSize {
		return controlrecord.ErrControlRecordTooBig
	}
	if err := a.Connector.Workspace().Validate(); err != nil {
		return err
	}
	if a.Connector.OriginFile == "-" && a.Connector.DescriptorFile == "-" {
		return errors.New("origin and descriptor cannot both consume stdin")
	}
	switch a.Command {
	case "context":
		return contextargs.Validate(*a, positional)
	case "origin":
		return origin.Validate(*a, positional)
	case "resolve", "result":
		if len(positional) != 1 {
			return errors.New("exactly one local task ID is required")
		}
		a.TaskID = positional[0]
		if err := recordid.ValidateTaskID(a.TaskID); err != nil {
			return err
		}
	}
	if err := resolution.Validate(a.Connector); err != nil {
		return err
	}
	if a.Connector.FenceUnattributedPartial {
		if a.Connector.ExpectedSpecSHA256 != "" {
			return command.SHA256("--expected-spec-sha256", a.Connector.ExpectedSpecSHA256)
		}
		return nil
	}
	if err := guards.Validate(*a); err != nil {
		return err
	}
	if a.Command == "result" {
		return result.Validate(a.Connector)
	}
	return nil
}
