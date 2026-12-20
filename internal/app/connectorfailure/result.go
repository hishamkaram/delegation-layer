package connectorfailure

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Result(response controlresponse.Envelope, err error) (controlresponse.Envelope, int, error) {
	code := 1
	if !taskdir.CleanupFault(err) && prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, task.ErrLockBusy) || errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, restartstate.ErrPrivateRuntimeRestartPending)
	}) {
		code = 3
	}
	if prooferr.DecisionIs(err, taskdir.ErrOriginClosed) {
		if response.Connector == nil {
			response.Connector = &connectorview.Response{}
		}
		response.Connector.CreationAttempt = "not_attempted"
	}
	result, code, cause := commandfailure.Result(response, err, code)
	Scrub(&result, code, cause)
	if response.Command == "context" && errors.Is(err, taskdir.ErrConnectorDisabled) {
		result.Failure = &failureview.Failure{Code: "root_cutover_required", Stage: "context-inspect", NextAction: "run_explicit_offline_cutover"}
	}
	if errors.Is(err, context.DeadlineExceeded) && response.Command == "result" {
		result.Failure = &failureview.Failure{Code: "result_verification_timeout", Stage: "verify-result", NextAction: "stop_and_report"}
		result.Error = "whole result verification exceeded its finite deadline; retrieve locally or explicitly configure compatible finite inner/client/HTTP deadlines"
	}
	return result, code, cause
}

// Every connector failure invalidates release/readiness proofs, including faults
// from final context validation or deferred cleanup after a mutation succeeded.
func Scrub(result *controlresponse.Envelope, code int, cause error) {
	if cause == nil && code == 0 {
		return
	}
	if result.Stop != nil {
		result.Stop.Terminated = false
	}
	connector := result.Connector
	if connector == nil {
		return
	}
	connector.Features = nil
	connector.RootToken = ""
	connector.ProjectToken = ""
	connector.WorkspaceConstraint = nil
	connector.ResultRange = nil
	connector.ExecutionClosure = nil
	connector.ExecutionClosurePending = ""
	connector.Inventory = nil
	connector.OriginBarrier = nil
	connector.OriginRegistered = nil
	if connector.Resolution == "permanently_refused" {
		connector.Resolution = "unresolved"
	}
}

// AfterClose scrubs even a stop response without connector metadata when
// the final guarded read fails validation.
func AfterClose(response controlresponse.Envelope, code int, cause, closeErr error) (controlresponse.Envelope, int, error) {
	response, code, cause = commandfailure.AfterClose(response, code, cause, closeErr)
	Scrub(&response, code, cause)
	return response, code, cause
}
