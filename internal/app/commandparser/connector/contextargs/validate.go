package contextargs

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"

	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
)

func validateSelection(a commandinput.Values) error {
	if a.Connector.IncludeNativeFeatures && a.Connector.Action != "inspect" {
		return errors.New("native feature projection applies only to context inspect")
	}
	if a.Connector.IncludeExecutionAssurance && a.Connector.Action != "inspect" {
		return errors.New("execution assurance capability applies only to context inspect")
	}
	if a.Cwd != "" && (a.Connector.Action != "inspect" || a.Connector.Workspace() != nil) {
		return errors.New("context cwd requires plain project inspection; workspace inspection uses relative-project")
	}
	if a.Connector.WorkspaceConstrained && a.Connector.Action == "inspect" {
		return errors.New("workspace-constrained requires initialize or explicit enable-connector")
	}
	if a.Connector.Workspace() != nil && a.Connector.Action != "inspect" {
		return errors.New("workspace selection only applies to inspection")
	}
	return nil
}

func Validate(a commandinput.Values, positional []string) error {
	if err := validateSelection(a); err != nil {
		return err
	}
	if a.Connector.ExpectedRoot != "" || a.Connector.ExpectedProject != "" || a.Connector.ExpectedProjectSHA256 != "" || a.Connector.OriginFile != "" {
		return errors.New("context does not accept task context or origin guards")
	}
	if a.Connector.Action != "inspect" && a.Connector.Action != "enable-connector" && a.Connector.Action != "initialize" {
		return errors.New("context requires inspect, initialize or enable-connector")
	}
	if a.Cwd != "" && !filepath.IsAbs(a.Cwd) {
		return errors.New("context cwd must be absolute")
	}
	if a.Connector.GatewayID != "" {
		if err := taskorigin.ValidateConnectorID(a.Connector.GatewayID); err != nil {
			return err
		}
	}
	return command.NoPositional("context", positional)
}
