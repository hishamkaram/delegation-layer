package schedule

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	scheduleargs "github.com/hishamkaram/delegation-layer/internal/app/commandparser/schedule"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulelookup"
)

func Query(a commandinput.Values) error {
	if schedulelookup.IsQuery(a) {
		return nil
	}
	return errors.New("schedule mutation requires an explicit operation")
}

func Mutation(a *commandinput.Values) error {
	if schedulelookup.IsQuery(*a) {
		return errors.New("schedule observation requires its read operation")
	}
	return scheduleargs.ValidateCreate(a)
}
