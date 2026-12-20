// Package connection bounds connection attempts and validates each remote operation response.
package connection

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

var ErrAdmissionAlreadySent = prooferr.NewVerdict("admission already sent; reconcile existing request")

// Exchange opens/revalidates a destination connection for each Call. Implementors
// must verify SSH trust and return its observed identity on every response.
type Exchange interface {
	Call(context.Context, protocol.Request) (protocol.Response, error)
}

func Call(ctx context.Context, exchange Exchange, retry RetryPolicy, request protocol.Request) (protocol.Response, error) {
	if exchange == nil {
		return protocol.Response{}, fmt.Errorf("%w: missing exchange", protocol.ErrProtocol)
	}
	if err := request.Validate(); err != nil {
		return protocol.Response{}, err
	}
	var response protocol.Response
	for attempt := 1; attempt <= MaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return response, err
		}
		// Admission timeout never grants another admission transmission.
		bounded, cancel := context.WithTimeout(ctx, protocol.DefaultOperationTimeout+time.Duration(request.WatchNanos))
		observed, err := exchange.Call(bounded, request)
		cancel()
		var received *VerifiedResponseError
		if errors.As(err, &received) {
			observed.Diagnostics = append(observed.Diagnostics, "connection_cleanup_incomplete")
			err = nil
		}
		if err == nil {
			return validateExchangeResponse(request, observed)
		}
		if prooferr.DecisionIs(err, ErrAdmissionAlreadySent) {
			request = existingOnly(request)
			continue
		}
		if !Transient(err) || attempt == MaxAttempts {
			return response, err
		}
		if request.Operation == protocol.Admit && !BeforeSend(err) {
			request = existingOnly(request)
		}
		if err = retry.Wait(ctx, attempt); err != nil {
			return response, err
		}
	}
	return response, errors.New("remote retries exhausted")
}

type OperationError struct {
	Code    string
	Message string
}

func (e *OperationError) Error() string { return "remote " + e.Code + ": " + e.Message }

func validateExchangeResponse(request protocol.Request, response protocol.Response) (protocol.Response, error) {
	if err := response.Validate(); err != nil {
		return protocol.Response{}, err
	}
	if request.Expected != nil {
		if err := request.Expected.Match(response.Identity); err != nil {
			return protocol.Response{}, err
		}
	}
	if response.Failure != nil {
		return response, &OperationError{Code: response.Failure.Code, Message: response.Failure.Message}
	}
	return response, nil
}

// Is preserves admission uncertainty through the machine-readable failure code.
func (e *OperationError) Is(target error) bool {
	return (target == protocol.ErrAcceptanceUnknown && e.Code == "acceptance_unknown") || (target == task.ErrLockBusy && e.Code == "storage_busy")
}

func existingOnly(request protocol.Request) protocol.Request {
	request.Operation = protocol.Reconcile
	request.BeforeWrite = nil
	request.ResourceGuards = nil
	return request
}
