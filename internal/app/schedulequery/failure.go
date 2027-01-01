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
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootrefusal"
)

var errScheduleQueryClose = errors.New("schedule query resource close failed")

func Failure(response controlresponse.Envelope, err error) (controlresponse.Envelope, int, error) {
	code := scheduleQueryErrorCode(err)
	response.ScheduleQueryError = &scheduleview.QueryErrorResponse{Code: code}
	message := fmt.Sprintf("schedule query failed (%s): %s", code, explain(code, err))
	return commandfailure.Result(response, failureview.Fixed(message, err), 1)
}

// Explain states why a schedule read failed, and one next step. closeErr is the
// fault of closing what the read opened.
func Explain(queryErr, closeErr error) string {
	if closeErr != nil {
		queryErr = errors.Join(queryErr, errScheduleQueryClose, closeErr)
	}
	return explain(scheduleQueryErrorCode(queryErr), queryErr)
}

// explain states the cause and one next step for a query error code.
func explain(code string, err error) string {
	if refused := rootrefusal.Of(err); refused != nil {
		return refused.Error()
	}
	switch code {
	case "migration_required":
		return "Stop the scheduler and run delegate scheduler migrate for the same state root."
	case "database_busy":
		return "Retry this read after database contention settles."
	case "not_found":
		var missing *contract.NotFoundError
		if errors.As(err, &missing) {
			return missing.Error()
		}
		return "This state root has no saved schedules; check --root."
	case "response_too_large":
		return "The answer does not fit in one JSON response. For a list or a history, ask for fewer entries with --limit."
	case "identity_mismatch", "invalid_evidence":
		return "A saved schedule or task record is damaged or belongs to another record; keep it and report this failure."
	case "unsupported_schema":
		return "A saved record was written by another Delegate version; use that version or a newer one."
	case "query_timeout":
		return "The database did not answer in time; run the same read again later."
	case "permission_denied":
		return "The operating system denied access to the schedule records; check the owner and mode of the state root."
	default:
		return "The schedule database could not be read; run delegate doctor --json with the same root."
	}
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
