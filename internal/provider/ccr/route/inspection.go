package route

import (
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	providerhelp "github.com/hishamkaram/delegation-layer/internal/provider/help"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

const InspectionRevision = "ccr-route-capability-v1"

type Capabilities struct {
	ResumeRoute bool `json:"resume_route"`
}

func Definition(request taskspec.TaskRecord, reference predicateref.PredicateRef, definition providerinspection.InspectionDefinition) (providerinspection.InspectionDefinition, error) {
	if reference != (predicateref.PredicateRef{}) {
		contract, err := ccrcontract.PreparationForReference(reference, request.Mode)
		if err != nil {
			return providerinspection.InspectionDefinition{}, err
		}
		if contract.Inspection == ccrcontract.LegacyInspection {
			return legacyInspectionDefinition(request, definition)
		}
	}
	return routeInspectionDefinition(definition)
}

// legacyInspectionDefinition retains the exact inspection proof shape used by
// CCR foreground v1 and v2 tasks. It is selected only from their stored
// predicate, so current tasks cannot be downgraded to the historical contract.
func legacyInspectionDefinition(request taskspec.TaskRecord, definition providerinspection.InspectionDefinition) (providerinspection.InspectionDefinition, error) {
	definition.Arguments = []string{"launch", "--", "--help"}
	definition.Project = helpProjector(request)
	snapshot, _, err := definition.Snapshot()
	return snapshot, err
}

func routeInspectionDefinition(definition providerinspection.InspectionDefinition) (providerinspection.InspectionDefinition, error) {
	definition.Revision = InspectionRevision
	definition.Arguments = []string{"launch", "--help"}
	definition.Project = func(output []byte) (json.RawMessage, error) {
		return controlrecord.MarshalCanonical(Capabilities{ResumeRoute: providerhelp.ContainsCLIFlag(output, "--resume-route")})
	}
	snapshot, _, err := definition.Snapshot()
	return snapshot, err
}
