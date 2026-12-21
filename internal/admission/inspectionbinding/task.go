package inspectionbinding

import (
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func validateInspectionTaskBinding(record inspectioncontract.RequestRecord, req taskspec.TaskRecord, definition providerinspection.InspectionDefinition) error {
	requestBytes, err := controlrecord.MarshalCanonical(req)
	if err != nil || record.TaskSHA256 != taskdigest.ComputeSHA256(requestBytes) || record.Binding.DefinitionRevision != definition.Revision {
		return task.ErrEvidenceFault
	}
	return nil
}

func validateStaticInspectionCandidate(record inspectioncontract.RequestRecord, definition providerinspection.InspectionDefinition, digest string) error {
	if record.Binding.DefinitionSHA256 != digest || !HelperMatches(record.Binding, definition) {
		return task.ErrEvidenceFault
	}
	return nil
}
