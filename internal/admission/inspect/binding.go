package inspect

import (
	"context"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorgroup "github.com/hishamkaram/delegation-layer/internal/supervisor/group"
	installedrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func prepareInspectionBinding(options InspectionOptions, candidate providercandidate.ProfileCandidate, supervisor *pueue.Client) (string, *pueue.Client, inspectioncontract.Binding, error) {
	runner, err := installedrunner.ResolveRunner(options.Runner, options.DefaultRunner)
	if err != nil {
		return "", nil, inspectioncontract.Binding{}, admissionfailure.AnnotateMissingInspectionStage("resolving worker", err)
	}
	definition, definitionSHA, err := candidate.Inspection.Snapshot()
	if err != nil {
		return "", nil, inspectioncontract.Binding{}, admissionfailure.AnnotateMissingInspectionStage("snapshotting definition", err)
	}
	capabilitySHA := ""
	if definition.RuntimeOnly() {
		capabilitySHA, err = providerinspection.RuntimeCapabilityDigest(definition)
		if err != nil {
			return "", nil, inspectioncontract.Binding{}, admissionfailure.AnnotateMissingInspectionStage("snapshotting capability", err)
		}
	}
	inspectionTimeout := inspectioncontract.TimeoutForRevision(definition.Revision)
	inspectionSupervisor, err := supervisor.WithObservationTimeout(inspectionTimeout)
	if err != nil {
		return "", nil, inspectioncontract.Binding{}, admissionfailure.AnnotateMissingInspectionStage("preparing inspection supervisor", err)
	}
	binding := installedInspectionBinding(options, definition, definitionSHA, capabilitySHA, runner, supervisor.Binding())
	return runner, inspectionSupervisor, binding, nil
}

func installedInspectionBinding(options InspectionOptions, definition providerinspection.InspectionDefinition, definitionSHA, capabilitySHA, runner string, supervisor supervisorref.SupervisorRef) inspectioncontract.Binding {
	return inspectioncontract.Binding{
		DefinitionRevision: definition.Revision, DefinitionSHA256: definitionSHA, CapabilitySHA256: capabilitySHA,
		HelperExecutable: definition.Executable, WorkerExecutable: runner,
		ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1,
		RunnerOwnership:    options.RunnerOwnership,
		WorkerExitProof:    inspectioncontract.WorkerExitProofGuardianWaitV1,
		Environment:        append([]string(nil), definition.Environment...), EnvironmentRecorded: true,
		Supervisor: supervisor,
	}
}

func ensureInspectionGroup(ctx context.Context, options InspectionOptions, store *taskdir.Store, supervisor *pueue.Client, timeout time.Duration) error {
	if options.PreserveGeneration {
		return supervisorgroup.EnsureInspectionGroupWithoutMigrationContext(ctx, store, supervisor, timeout)
	}
	return supervisorgroup.EnsureInspectionGroupWithMigrationContext(ctx, store, supervisor, timeout, false)
}
