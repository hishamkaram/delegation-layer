package submissionview

import (
	"errors"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submissionresult"

	capabilityview "github.com/hishamkaram/delegation-layer/internal/app/capability"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"

	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestSubmissionClosurePreservesPrimaryFailureClassification(t *testing.T) {
	closeFault := errors.New("task close failed")
	for _, test := range []struct {
		name    string
		primary error
		status  string
	}{
		{name: "successful submission", status: "created"},
		{name: "identity failure", primary: taskfault.ErrIdentityMismatch, status: "created"},
		{name: "primary authentication failure", primary: providercontract.ErrAuthenticationBlocked, status: capabilityview.PreflightBlocked},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := controlresponse.New("dispatch")
			response.Status = "created"
			response.Failure = &failureview.Failure{Code: "old_recovery"}
			submitted := submissionresult.SubmissionResult{
				Stage: submissionresult.SubmissionRunnerValidation, Failure: test.primary,
				PermitReleaseError: providercontract.ErrAuthenticationBlocked, TaskCloseError: closeFault,
			}
			result, exitCode, resultErr := Result(response, submitted)
			if exitCode != 1 || result.Status != test.status || result.Failure != nil {
				t.Fatalf("closure changed primary classification: %+v", result)
			}
			if !errors.Is(resultErr, providercontract.ErrAuthenticationBlocked) || !errors.Is(resultErr, closeFault) || (test.primary != nil && !errors.Is(resultErr, test.primary)) {
				t.Fatalf("lost primary or closure cause: %v", resultErr)
			}
			if result.Error != submitted.Err().Error() {
				t.Fatalf("closure order changed: got %q want %q", result.Error, submitted.Err())
			}
		})
	}
}
