package guards

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
)

func Validate(a commandinput.Values) error {
	required := a.Command == "resolve" || a.Command == "dispatch"
	if !required && !a.Connector.HasGuards() {
		return nil
	}
	if a.Connector.ExpectedProject != "" && a.Connector.ExpectedProjectSHA256 != "" {
		return errors.New("choose raw project or project digest guard")
	}
	if a.Connector.ExpectedProjectSHA256 != "" {
		if err := command.SHA256("--expected-project-sha256", a.Connector.ExpectedProjectSHA256); err != nil {
			return err
		}
	}
	if a.Connector.ExpectedRoot == "" || (a.Connector.ExpectedProject == "" && a.Connector.ExpectedProjectSHA256 == "") || a.Connector.OriginFile == "" {
		return errors.New("guarded task controls require expected root, project and immutable origin together")
	}
	if a.Connector.ExpectedSpecSHA256 != "" {
		return command.SHA256("--expected-spec-sha256", a.Connector.ExpectedSpecSHA256)
	}
	return nil
}
