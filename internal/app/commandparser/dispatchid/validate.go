package dispatchid

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func Validate(a commandinput.Values) error {
	for _, id := range []string{a.TaskID, a.ResumeTask} {
		if id != "" {
			if err := recordid.ValidateTaskID(id); err != nil {
				return err
			}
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
