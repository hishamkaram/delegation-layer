package dispatchid

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
)

func Validate(a commandinput.Values) error {
	if a.TaskID != "" {
		if err := command.ID("--id", a.TaskID); err != nil {
			return err
		}
	}
	if a.ResumeTask != "" {
		if err := command.ID("--resume-task", a.ResumeTask); err != nil {
			return err
		}
	}
	if a.TaskID != "" && a.TaskID == a.ResumeTask {
		return errors.New("continuation requires a different task ID")
	}
	if a.Auto && a.ResumeTask != "" {
		return errors.New("automatic dispatch cannot resume a predecessor")
	}
	return nil
}
