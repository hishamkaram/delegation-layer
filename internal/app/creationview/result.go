package creationview

import (
	capabilityview "github.com/hishamkaram/delegation-layer/internal/app/capability"
	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/exitcode"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/submissionview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
)

func Result(response controlresponse.Envelope, provider string, created taskcreation.CreationResult) (controlresponse.Envelope, int, error) {
	if created.Capability != nil {
		capability := capabilityview.Runtime(provider, created.Capability.Description, created.Capability.Runtime)
		response.Capability = &capability
	}
	switch created.TaskRecord {
	case taskcreation.CreationRecordUnobserved:
		// The caller may already have observed a record before falling back.
	case taskcreation.CreationRecordUnknown:
		response.TaskRecord = "unknown"
	case taskcreation.CreationRecordCreated:
		response.TaskRecord = "created"
	case taskcreation.CreationRecordNotCreated:
		response.TaskRecord = "not_created"
	}
	if created.Submission != nil {
		result, code, cause := submissionview.Result(response, *created.Submission)
		if cause != nil {
			cause = created.Err()
			result.SetError(cause)
		}
		return result, code, cause
	}
	fallback := 1
	if created.Stage == taskcreation.CreationAdmission || created.Stage == taskcreation.CreationProfile {
		fallback = 2
	}
	code := exitcode.Classify(created.Err(), fallback)
	if created.Stage == taskcreation.CreationCapture {
		code = 1
	}
	return commandfailure.Result(response, created.Err(), code)
}
