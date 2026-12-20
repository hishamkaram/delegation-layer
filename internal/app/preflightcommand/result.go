package preflightcommand

import (
	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	capabilityview "github.com/hishamkaram/delegation-layer/internal/app/capability"
	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/exitcode"
)

func result(response controlresponse.Envelope, observed admissionstatic.PreflightResult, err error) (controlresponse.Envelope, int, error) {
	if observed.Description == nil {
		return commandfailure.Result(response, err, 2)
	}
	report, status := capabilityview.Preflight(observed, err)
	response.Capability = &report
	response.Status = status
	if err != nil {
		return commandfailure.Result(response, err, exitcode.Classify(err, 2))
	}
	return response, 0, nil
}
