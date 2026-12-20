package priorresolution

import (
	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
)

type PredecessorOptions struct {
	Admission  admissionstatic.StaticOptions
	Supervisor supervisorconfiguration.AdmissionOptions
}
