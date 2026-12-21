package commandfailure

import (
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

// Result applies the public command error contract without exposing invocation state.
func Result(envelope controlresponse.Envelope, err error, code int) (controlresponse.Envelope, int, error) {
	Set(&envelope, err)
	return envelope, code, err
}

// AfterClose preserves an established result on successful cleanup. A close
// fault replaces its guidance and exit code while retaining the original cause.
func AfterClose(envelope controlresponse.Envelope, code int, prior, closeErr error) (controlresponse.Envelope, int, error) {
	if closeErr == nil {
		return envelope, code, prior
	}
	cause := Close(&envelope, prior, closeErr)
	return envelope, 1, cause
}
