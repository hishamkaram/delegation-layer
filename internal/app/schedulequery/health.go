package schedulequery

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
)

func scheduleHealth(ctx context.Context, store contract.Store, id string, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	reliability, ok := store.(contract.ReliabilityStore)
	if !ok {
		return commandfailure.Result(response, errors.New("scheduler reliability storage unavailable"), 1)
	}
	health, err := reliability.Health(ctx, id, time.Now().UTC())
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	response.ScheduleHealth = &health
	return response, 0, nil
}
