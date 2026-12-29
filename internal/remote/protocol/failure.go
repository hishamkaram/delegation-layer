package protocol

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// FailureResponse projects a classified operation error onto the protocol.
func FailureResponse(code string, cause error) *Failure {
	return &Failure{Code: code, Message: cause.Error()}
}

// maxRefusalMessageBytes bounds the refusal text an origin keeps.
const maxRefusalMessageBytes = 4096

// Refusal explains a request the destination did not admit. A protocol failure
// comes first; otherwise the public code and text of the Delegate response are
// used. A part that is absent or malformed keeps its value from fallback.
func (r Response) Refusal(fallback Failure) Failure {
	if r.Failure != nil {
		return *r.Failure
	}
	var reported struct {
		Error   string `json:"error"`
		Failure struct {
			Code string `json:"code"`
		} `json:"failure"`
	}
	if json.Unmarshal(r.Envelope, &reported) != nil {
		return fallback
	}
	if reported.Failure.Code != "" {
		fallback.Code = reported.Failure.Code
	}
	if reported.Error != "" {
		fallback.Message = boundedMessage(reported.Error)
	}
	return fallback
}

func boundedMessage(message string) string {
	if len(message) <= maxRefusalMessageBytes {
		return message
	}
	return strings.ToValidUTF8(message[:maxRefusalMessageBytes], "") + "..."
}

// BindingFailure classifies one passive request read for an existing task.
// Missing evidence leaves admission unknown. Other read failures cannot
// establish a mismatch unless the store itself proved the record identity
// wrong. Keep paths and untrusted record contents off the wire.
func (r Request) BindingFailure(stored *taskspec.TaskRecord, readErr error) *Failure {
	if task.RecordAbsent(readErr) {
		return FailureResponse("acceptance_unknown", ErrAcceptanceUnknown)
	}
	if prooferr.AllErrorCauses(readErr, func(cause error) bool { return prooferr.DecisionIs(cause, taskfault.ErrIdentityMismatch) }) {
		return FailureResponse("identity_mismatch", taskfault.ErrIdentityMismatch)
	}
	if readErr != nil || stored == nil {
		return &Failure{Code: "evidence_unavailable", Message: requestReadFailure(readErr)}
	}
	if r.IntentSHA256 == "" || stored.Remote == nil || stored.Remote.IntentSHA256 != r.IntentSHA256 {
		return FailureResponse("identity_mismatch", ErrIdentity)
	}
	return nil
}

func requestReadFailure(err error) string {
	if prooferr.ContextInterruptionOnly(err) {
		if errors.Is(err, context.DeadlineExceeded) {
			return "destination request read interrupted: context deadline exceeded"
		}
		return "destination request read interrupted: context canceled"
	}
	return "cannot verify the stored request; inspect task evidence at the destination"
}
