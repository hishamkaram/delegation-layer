package tasklifecycle

import (
	admissioncore "github.com/hishamkaram/delegation-layer/internal/admission"
	"github.com/hishamkaram/delegation-layer/internal/task"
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
	Capability *admissioncore.CapabilityEvidence
	TaskRecord CreationRecordObservation
	Supervisor *task.SupervisorRef // Exact binding persisted in newly created metadata.
	Submission *SubmissionResult
	Stage      CreationStage
	Failure    error
}

type CreationOptions struct {
	Admission             admissioncore.PreparationOptions
	PublisherVersion      string
	OpenValidationStore   admissioncore.SubmissionStoreOpener
	ObserveValidationRoot admissioncore.SubmissionRootObserver
}
