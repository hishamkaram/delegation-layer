package projection

import (
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
)

func ApplyAssessment(control *controlresponse.SupervisorControl, assessment supervisormaintenance.MaintenanceAssessment) {
	control.ActiveWork = assessment.ActiveWork
	control.MigrationReadiness = assessment.Readiness
	control.FirstBlocker = assessment.FirstBlocker
}

// A diagnostic after an RPC failure is a later observation, not a reconstruction
// of the resident's original cause. Preserve that cause and its result code.
func AttachDiagnostic(control, diagnostic *controlresponse.SupervisorControl) {
	if diagnostic == nil || diagnostic.ObservedAt == "" {
		return
	}
	control.ActiveWork = diagnostic.ActiveWork
	control.MigrationReadiness = diagnostic.MigrationReadiness
	control.FirstBlocker = diagnostic.FirstBlocker
	control.DiagnosticSnapshotAt = diagnostic.ObservedAt
}
