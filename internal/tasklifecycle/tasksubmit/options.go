package tasksubmit

import (
	admissionsubmission "github.com/hishamkaram/delegation-layer/internal/admission/submission"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
)

type SubmissionOptions struct {
	Supervisor          superroute.SupervisorOptions
	RequestedRunner     string
	DefaultRunner       string
	OpenValidationStore admissionsubmission.SubmissionStoreOpener
	// ObserveValidationRoot lets new-task validation borrow the open admission
	// store after re-reading the root metadata; without it, validation opens
	// its own store through OpenValidationStore.
	ObserveValidationRoot admissionsubmission.SubmissionRootObserver
}
