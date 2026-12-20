package continuation

import (
	"errors"
	"flag"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/connector"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/content"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	fs.StringVar(&a.TaskID, "task", "", "predecessor task ID")
	fs.StringVar(&a.SuccessorTaskID, "id", "", "stable successor task ID")
	fs.StringVar(&a.Brief, "brief", "", "optional follow-up brief file")
	fs.StringVar(&a.Config.Budget, "budget", "", "required continuation budget: positive duration or unlimited")
	fs.StringVar(&a.Config.Model, "model", "", "continuation model override")
	fs.StringVar(&a.Config.Effort, "effort", "", "continuation effort override")
}

func Validate(a *commandinput.Values, positional []string) error {
	if err := command.NoPositional("continue", positional); err != nil {
		return err
	}
	if a.TaskID == "" {
		return errors.New("continue requires --task TASK_ID")
	}
	if strings.HasPrefix(a.TaskID, "remote:") {
		return errors.New("continue is unsupported for remote references")
	}
	if err := recordid.ValidateTaskID(a.TaskID); err != nil {
		return err
	}
	if err := content.ValidateSources(a.Brief, a.BriefBytes, false); err != nil {
		return err
	}
	if a.Brief != "" && !filepath.IsAbs(a.Brief) {
		return errors.New("continue --brief must be an absolute path")
	}
	if err := validateContinuationIdentity(a); err != nil {
		return err
	}
	_, err := config.ParseExecutionBudget(a.Config.Budget)
	return err
}

func validateContinuationIdentity(a *commandinput.Values) error {
	if a.SuccessorTaskID != "" {
		if err := recordid.ValidateTaskID(a.SuccessorTaskID); err != nil {
			return err
		}
		if a.SuccessorTaskID == a.TaskID {
			return errors.New("successor must differ from predecessor")
		}
	}
	if a.Connector.HasGuards() {
		if err := connector.Validate(a, nil); err != nil {
			return err
		}
		if a.SuccessorTaskID == "" || a.Connector.SuccessorOriginFile == "" || a.Connector.ExpectedSpecSHA256 == "" {
			return errors.New("guarded continue requires successor id, fresh origin and expected predecessor spec")
		}
		if a.Connector.SuccessorOriginFile == "-" && a.Connector.OriginFile == "-" {
			return errors.New("predecessor and successor origins cannot both consume stdin")
		}
	}
	return nil
}
