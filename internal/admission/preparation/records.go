package preparation

import (
	admissioncapability "github.com/hishamkaram/delegation-layer/internal/admission/capability"
	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
)

type PreparedAdmission struct {
	Profile          providerprofile.PreparedProfile
	Supervisor       *pueue.Client
	RunnerExecutable string
	RunnerOwnership  string
	Capability       admissioncapability.CapabilityEvidence
}

type PreparationOptions struct {
	Profiles         admissionprofile.Profiles
	Supervisor       supervisorconfiguration.AdmissionOptions
	DescribeProvider admissioncapability.ProviderDescriptionReader
	// ReportStageCleanup is passed to inspection admission; see
	// InspectionOptions.ReportStageCleanup.
	ReportStageCleanup func(error)
}
