// Package commandcapture retains the public response, exit status and cause from one command invocation.
package commandcapture

import (
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

type Result struct {
	Response controlresponse.Envelope
	Code     int
	Err      error
}

func Of(response controlresponse.Envelope, code int, err error) Result {
	return Result{Response: response, Code: code, Err: err}
}
