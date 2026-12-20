package commandfailure

import (
	"errors"

	capabilityview "github.com/hishamkaram/delegation-layer/internal/app/capability"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func Set(response *controlresponse.Envelope, err error) {
	if errors.Is(err, providercontract.ErrAuthenticationBlocked) {
		response.Status = capabilityview.PreflightBlocked
	}
	response.SetError(err)
}

func Close(response *controlresponse.Envelope, prior, err error) error {
	joined := prooferr.JoinOutcome(prior, err)

	// The command error owns failure authority. A new close fault
	// invalidates recovery selected before closing; the wire projection
	// must classify the complete error rather than an earlier pending one.
	response.Failure = nil
	response.SetError(joined)
	if control := response.SupervisorControl; control != nil {
		control.NextAction = "stop_and_report"
	}
	return joined
}
