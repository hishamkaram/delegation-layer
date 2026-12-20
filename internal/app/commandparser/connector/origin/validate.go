package origin

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"

	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
)

func Validate(a commandinput.Values, positional []string) error {
	c := a.Connector
	if c.ExpectedProject != "" || c.ExpectedProjectSHA256 != "" || c.OriginFile != "" || c.Workspace() != nil {
		return errors.New("origin does not accept task project or origin guards")
	}
	if c.Action != "barrier" && c.Action != "inventory" && c.Action != "reopen" {
		return errors.New("origin requires barrier, inventory or reopen")
	}
	if err := taskorigin.ValidateConnectorID(c.GatewayID); err != nil {
		return err
	}
	if err := taskorigin.ValidateConnectorID(c.Generation); err != nil {
		return err
	}
	if c.ExpectedRoot == "" {
		return errors.New("origin requires expected root context")
	}
	return command.NoPositional("origin", positional)
}
