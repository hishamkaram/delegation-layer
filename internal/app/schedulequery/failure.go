package schedulequery

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/pathstate"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

var errScheduleQueryClose = errors.New("schedule query resource close failed")

func Failure(response controlresponse.Envelope, err error) (controlresponse.Envelope, int, error) {
	code := scheduleQueryErrorCode(err)
	response.ScheduleQueryError = &scheduleview.QueryErrorResponse{Code: code}
	message := fmt.Sprintf("schedule query failed (%s)", code)
	if code == "migration_required" {
		message += "; stop the scheduler and run delegate scheduler migrate for the same state root"
	}
	if code == "database_busy" {
		message += "; retry this read after database contention settles"
	}
	return commandfailure.Result(response, failureview.Fixed(message, err), 1)
}

func AfterClose(result controlresponse.Envelope, code int, prior, closeErr error) (controlresponse.Envelope, int, error) {
	if closeErr != nil {
		closeErr = errors.Join(errScheduleQueryClose, closeErr)
		return Failure(result, errors.Join(prior, closeErr))
	}
	return result, code, prior
}

func scheduleQueryErrorCode(err error) string {
	switch {
	case errors.Is(err, contract.ErrMigrationRequired):
		return "migration_required"
	case errors.Is(err, commandoutput.ErrJSONResponseTooLarge):
		return "response_too_large"
	case prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch):
		return "identity_mismatch"
	case errors.Is(err, taskfault.ErrUnsupportedSchema):
		return "unsupported_schema"
	case prooferr.DecisionIs(err, task.ErrEvidenceFault), prooferr.DecisionIs(err, task.ErrInvariantFault), prooferr.DecisionIs(err, controlrecord.ErrDuplicateKey), prooferr.DecisionIs(err, controlrecord.ErrTrailingJSON):
		return "invalid_evidence"
	case errors.Is(err, errScheduleQueryClose):
		// A failed cleanup is a concrete operational fault, not a busy read.
		return "query_failed"
	case pathstate.OnlyMissing(err):
		return "not_found"
	case errors.Is(err, task.ErrLockBusy):
		return "database_busy"
	case errors.Is(err, context.DeadlineExceeded):
		return "query_timeout"
	case errors.Is(err, fs.ErrPermission):
		return "permission_denied"
	default:
		return "query_failed"
	}
}
