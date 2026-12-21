package resolution

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
)

func Validate(c commandinput.ConnectorArguments) error {
	if c.ResumeAdmission && c.ExpectedProjectSHA256 != "" {
		return errors.New("admission recovery requires a raw live project binding")
	}
	actions := 0
	for _, selected := range []bool{c.ResumeAdmission, c.FenceIfAbsent, c.FenceUnattributedPartial} {
		if selected {
			actions++
		}
	}
	if actions > 1 {
		return errors.New("choose one explicit resolve action")
	}
	if c.ResumeAdmission && c.ExpectedSpecSHA256 == "" {
		return errors.New("existing recovery requires expected spec digest")
	}
	if c.FenceUnattributedPartial && (c.ExpectedRoot == "" || c.ExpectedProject == "" || c.OriginFile != "") {
		return errors.New("unattributed partial proof requires root/project guards and no guessed origin")
	}
	return nil
}
