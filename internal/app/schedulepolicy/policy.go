package schedulepolicy

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	schedulequota "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/quota"
)

func Execute(ctx context.Context, store contract.Store, a commandinput.Values, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	reliability, ok := store.(contract.ReliabilityStore)
	if !ok {
		return commandfailure.Result(response, errors.New("scheduler policy storage unavailable"), 1)
	}
	p, err := reliability.QuotaPolicy(ctx, a.ScheduleID)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	if a.SchedulePolicyOperation == "set" {
		switch a.ScheduleQuotaHold {
		case "on":
			p.Enabled = true
		case "off":
			p.Enabled = false
		case "":
		default:
			return commandfailure.Result(response, errors.New("quota-hold must be on or off"), 2)
		}
		if a.ScheduleQuotaMaxHold != "" {
			p.MaxHold, err = time.ParseDuration(a.ScheduleQuotaMaxHold)
			if err != nil {
				return commandfailure.Result(response, err, 2)
			}
		}
		if a.ScheduleQuotaHold == "" && a.ScheduleQuotaMaxHold == "" {
			return commandfailure.Result(response, errors.New("policy set requires --quota-hold or --quota-max-hold"), 2)
		}
		if err = schedulequota.ValidateQuotaPolicy(p); err != nil {
			return commandfailure.Result(response, err, 2)
		}
		if err = reliability.SetQuotaPolicy(ctx, a.ScheduleID, p); err != nil {
			return commandfailure.Result(response, err, 1)
		}
		p, err = reliability.QuotaPolicy(ctx, a.ScheduleID)
		if err != nil {
			return commandfailure.Result(response, err, 1)
		}
	}
	response.SchedulePolicy = &p
	return response, 0, nil
}
