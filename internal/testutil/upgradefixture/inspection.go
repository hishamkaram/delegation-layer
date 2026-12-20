package main

import (
	"context"
	"time"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// openFixtureInspection uses the same runtime definition and digest constructors
// as production admission. It creates no worker and requires no native backend.
func openFixtureInspection(ctx context.Context, store *taskdir.Store, workspace, id, helper, worker string, supervisor supervisorref.SupervisorRef) (*inspectionop.Operation, error) {
	brief := []byte("Owned upgrade-maintenance fixture")
	request := taskspec.TaskRecord{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: id,
		Provider: "pi:json", Mode: "read-only", CanonicalCwd: workspace,
		RequestedConfig: taskrequest.TaskConfig{Permission: "read-only", Budget: "1m0s"}, BudgetNanos: int64(time.Minute),
		BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief)),
	}
	definition, err := providerinspection.NewRuntimeInspectionDefinition(providercli.CLIInfo{Path: worker}, workspace, []string{}, providercontract.RuntimeCapability{HelpArgs: []string{"1"}})
	if err != nil {
		return nil, err
	}
	_, definitionDigest, err := definition.Snapshot()
	if err != nil {
		return nil, err
	}
	capabilityDigest, err := providerinspection.RuntimeCapabilityDigest(definition)
	if err != nil {
		return nil, err
	}
	return inspectionop.OpenConcurrentOperationContext(ctx, store, request, inspectioncontract.Binding{
		DefinitionRevision: definition.Revision, DefinitionSHA256: definitionDigest, CapabilitySHA256: capabilityDigest,
		HelperExecutable: helper, WorkerExecutable: worker, ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1,
		RunnerOwnership: taskmeta.RunnerOwnershipManaged, WorkerExitProof: inspectioncontract.WorkerExitProofGuardianWaitV1,
		Environment: definition.Environment, EnvironmentRecorded: true, Supervisor: supervisor,
	}, time.Now())
}
