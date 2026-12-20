package metarecord

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskenv "github.com/hishamkaram/delegation-layer/internal/task/environment"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtime"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func validateMetaConfiguration(r *MetaRecord) error {
	if err := taskenv.ValidateEnvironment(r.Environment); err != nil {
		return err
	}
	if err := predicateref.ValidatePredicateRef(r.Predicate); err != nil {
		return err
	}
	// meta.json has no nanosecond projection; its budget text is checked
	// against the projection it derives.
	budget, err := policy.ParseExecutionBudget(r.RequestedConfig.Budget)
	if err != nil {
		return err
	}
	if _, err := taskrequest.ValidateSaved(r.RequestedConfig, r.Predicate.Mode, budget.Nanos()); err != nil {
		return err
	}
	if err := taskrequest.ValidateNativeTimeout(r.Predicate.Adapter, r.RequestedConfig, budget); err != nil {
		return err
	}
	if !recordtext.Nonblank(r.Containment) || !recordtext.Nonblank(r.Approval) || r.Containment != r.EffectiveConfig.Containment || r.Approval != r.EffectiveConfig.Approval {
		return errors.New("missing or inconsistent effective containment and approval")
	}
	if err := effectivepolicy.ValidateEffectiveConfig(r.EffectiveConfig); err != nil {
		return err
	}
	return validateMetaRuntime(r)
}

func validateMetaRuntime(r *MetaRecord) error {
	if !filepath.IsAbs(r.ProviderExecutable) || filepath.Clean(r.ProviderExecutable) != r.ProviderExecutable {
		return errors.New("provider executable must be a resolved absolute path")
	}
	if r.RunnerExecutable != "" && (!filepath.IsAbs(r.RunnerExecutable) || filepath.Clean(r.RunnerExecutable) != r.RunnerExecutable) {
		return errors.New("runner executable must be a resolved absolute path")
	}
	if r.RunnerOwnership != "" && r.RunnerOwnership != RunnerOwnershipManaged && r.RunnerOwnership != RunnerOwnershipCustom {
		return errors.New("invalid runner ownership")
	}
	if err := validateMetaRuntimeObservation(r); err != nil {
		return err
	}
	if !recordtext.Nonblank(r.PublisherBuild) || !recordtext.Nonblank(r.PublisherVersion) {
		return errors.New("missing publisher build/version")
	}
	if err := supervisorref.ValidateSupervisorRef(r.SupervisorConfig); err != nil {
		return err
	}
	return recordtime.Validate(r.CreatedAt)
}

func validateMetaRuntimeObservation(r *MetaRecord) error {
	if r.RuntimePreflightSHA256 != "" {
		if err := taskdigest.ValidateSHA256(r.RuntimePreflightSHA256); err != nil || r.ProviderVersion != "" || !r.EnvironmentRecorded {
			return errors.New("invalid pending runtime preflight")
		}
		return nil
	}
	if r.ProviderVersion != "" && !recordtext.Nonblank(r.ProviderVersion) {
		return errors.New("blank provider version")
	}
	return nil
}
