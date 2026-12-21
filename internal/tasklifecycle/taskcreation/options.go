package taskcreation

import (
	admissioncapability "github.com/hishamkaram/delegation-layer/internal/admission/capability"
	admissionpreparation "github.com/hishamkaram/delegation-layer/internal/admission/preparation"
	admissionsubmission "github.com/hishamkaram/delegation-layer/internal/admission/submission"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submissionresult"
)

type CreationStage uint8

const (
	CreationAdmission CreationStage = iota
	CreationProfile
	CreationBrief
	CreationCapture
	CreationRecord
	CreationResources
)

type CreationRecordObservation uint8

const (
	CreationRecordUnobserved CreationRecordObservation = iota
	CreationRecordUnknown
	CreationRecordCreated
	// CreationRecordNotCreated is proven only by a refusal that the store
	// makes before any write, such as the permanent ID fence of a retired task.
	CreationRecordNotCreated
)

// CreationResult contains observations, not journal authority. Submission keeps
// the primary failure separate from later closure faults for faithful projection.
type CreationResult struct {
	Capability *admissioncapability.CapabilityEvidence
	TaskRecord CreationRecordObservation
	Supervisor *supervisorref.SupervisorRef // Exact binding persisted in newly created metadata.
	Submission *submissionresult.SubmissionResult
	Stage      CreationStage
	Failure    error
}

type CreationOptions struct {
	Admission             admissionpreparation.PreparationOptions
	PublisherVersion      string
	OpenValidationStore   admissionsubmission.SubmissionStoreOpener
	ObserveValidationRoot admissionsubmission.SubmissionRootObserver
}
