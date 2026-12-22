package collectionview

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/taskview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collection"
)

// ErrTaskInterrupted is collect's operational failure for a turn whose native
// lifetime closed without a seal or outcome. Status reports the same
// observation successfully because observing it is not a failure.
var ErrTaskInterrupted = errors.New("task was interrupted before it published an outcome")

func Pending(response controlresponse.Envelope, observed collection.CollectionResult, err error) (controlresponse.Envelope, int, error) {
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	if observed.OperatorDisposition != nil {
		return commandfailure.Result(response, errors.New("task has a maintenance-only administrative settlement; native execution remains unknown"), 1)
	}
	if observed.CancelledBeforeLaunch {
		return commandfailure.Result(response, errors.New(taskview.CancellationMessage), 1)
	}
	if observed.Interrupted() {
		return commandfailure.Result(response, ErrTaskInterrupted, 1)
	}
	if observed.Waiting {
		return response, 3, nil
	}
	return response, 0, nil
}
