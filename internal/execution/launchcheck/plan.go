package launchcheck

import (
	"errors"
	"fmt"
	"path/filepath"

	launch "github.com/hishamkaram/delegation-layer/internal/execution/plan"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/startrecord"
)

func Match(p launch.Plan, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, allowRuntimeRefresh bool) error {
	if !launchfiles.CompareInputFiles(p.InputFiles, meta.InputFiles) || !launchfiles.CompareOutputArtifacts(p.OutputArtifacts, meta.OutputArtifacts) || p.OutputWriterContract != meta.OutputWriterContract {
		return taskfault.ErrIdentityMismatch
	}
	if (!allowRuntimeRefresh && p.Executable != meta.ProviderExecutable) || p.Directory != req.CanonicalCwd || !p.Predicate.Equal(meta.Predicate) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func validatePlanRuntimeIdentity(plan launch.Plan) error {
	identity := plan.ProviderRuntime
	if plan.RuntimePreflightSHA256 != "" && identity != (launchstamp.ProviderRuntimeIdentity{}) {
		return taskfault.ErrIdentityMismatch
	}
	if err := launchstamp.ValidateProviderRuntimeIdentity(identity); err != nil {
		return taskfault.ErrIdentityMismatch
	}
	if identity.Executable == "" {
		return nil
	}
	if identity.Executable != plan.Executable || identity.SHA256 != plan.ExecutableSHA256 {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func validatePlanRuntimeEvidence(plan launch.Plan) error {
	if err := launchstamp.ValidateProviderRuntimeEvidenceIdentity(plan.ProviderRuntime); err != nil {
		return taskfault.ErrIdentityMismatch
	}
	return validatePlanRuntimeIdentity(plan)
}

func Preflight(admitted, refreshed launch.Plan) error {
	if refreshed.RuntimePreflightSHA256 != "" {
		return fmt.Errorf("%w: required runtime preflight is still pending", taskfault.ErrIdentityMismatch)
	}
	if admitted.RuntimePreflightSHA256 != "" && refreshed.ProviderRuntime.Executable == "" {
		return fmt.Errorf("%w: runtime preflight did not return an observed provider identity", taskfault.ErrIdentityMismatch)
	}
	return validatePlanRuntimeEvidence(refreshed)
}

func Permit(guard *startrecord.ProviderStartRecord, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord) error {
	requestedBudget, budgetErr := req.ExecutionBudget()
	guardBudget, guardErr := guard.ExecutionBudget()
	if budgetErr != nil || guardErr != nil {
		return errors.Join(budgetErr, guardErr)
	}
	if requestedBudget != guardBudget {
		return task.ErrInvalidPermit
	}
	if guard.RootID != meta.RootID || guard.TaskID != req.TaskID || guard.SpecSHA256 != meta.SpecSHA256 {
		return task.ErrInvalidPermit
	}
	return nil
}

// Runtime checks the paths and recorded runtime before every launch binding.
func Runtime(p launch.Plan) error {
	if !filepath.IsAbs(p.Executable) || !filepath.IsAbs(p.Directory) {
		return errors.New("launch executable and cwd must be absolute")
	}
	return validatePlanRuntimeIdentity(p)
}
