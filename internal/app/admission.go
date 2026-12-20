package app

import (
	"github.com/hishamkaram/delegation-layer/internal/admission/failure"
	admissioninspect "github.com/hishamkaram/delegation-layer/internal/admission/inspect"
	admissionprep "github.com/hishamkaram/delegation-layer/internal/admission/preparation"
	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	"github.com/hishamkaram/delegation-layer/internal/app/lifetimediag"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	supervisorselection "github.com/hishamkaram/delegation-layer/internal/supervisor/selection"
	supervisortime "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func admissionPreparationOptions(deps Dependencies) admissionprep.PreparationOptions {
	return admissionprep.PreparationOptions{Profiles: admissionProfiles(deps), ReportStageCleanup: lifetimediag.StageCleanupReporter(deps.ReportDiagnostic), Supervisor: supervisorAdmissionOptions(deps, deps.SupervisorOptions), DescribeProvider: func(id string) (providercontract.Description, error) {
		registration, err := deps.normalized().Catalog.Lookup(id)
		return registration.Description, err
	}}
}

func staticAdmissionOptions(deps Dependencies) admissionstatic.StaticOptions {
	normalized := deps.normalized()
	return admissionstatic.StaticOptions{Catalog: normalized.Catalog, Profiles: admissionProfiles(normalized)}
}

func prepareAdmissionExecutables(a Arguments, deps Dependencies, root string) (string, error) {
	prepared, err := supervisorselection.PrepareAdmissionExecutables(supervisorAdmissionSelection(a, deps), supervisorAdmissionOptions(deps, deps.SupervisorOptions), root)
	return prepared.Executable, failure.WithStage(prepared.FailureStage, err)
}

func requestedRunnerOwnership(a Arguments, deps Dependencies) string {
	return supervisorselection.RequestedRunnerOwnership(supervisorAdmissionSelection(a, deps))
}

func admissionQueueRepairRunner(a Arguments, deps Dependencies, taskRunner string) (string, error) {
	return supervisorselection.AdmissionQueueRepairRunner(supervisorAdmissionSelection(a, deps), supervisorAdmissionOptions(deps, deps.SupervisorOptions), taskRunner)
}

func preparePrivateAdmissionSupervisor(deps Dependencies, store *taskdir.Store, options pueue.Options) (*pueue.Client, error) {
	ctx, cancel := supervisortime.ControlContext(options)
	defer cancel()
	return (supervisorcontrol.ControlRuntime{Options: options, Lookup: deps.supervisorLookup(), Routing: deps.infrastructureRouting()}).PreparePrivateAdmission(ctx, store)
}

func admissionInspectionOptions(a Arguments, deps Dependencies) admissioninspect.InspectionOptions {
	return admissioninspect.InspectionOptions{ReportStageCleanup: lifetimediag.StageCleanupReporter(deps.ReportDiagnostic), Runner: a.Runner, DefaultRunner: deps.RunnerExecutable, RunnerOwnership: requestedRunnerOwnership(a, deps), PreserveGeneration: a.savedSupervisor != nil}
}
