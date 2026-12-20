package profile

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider"
	fixtureconfig "github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/config"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/evaluation"
	fixtureidentity "github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/identity"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/environment"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/reference"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/settings"
)

const fixtureObservedVersion = "fixture-v2"

// Source identifies the sibling configuration. Prepare reads it only on request.
type Source string

func (source Source) Prepare(request taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
	if request.Provider != fakeprovider.Provider || request.Mode != fakeprovider.Mode {
		return providerprofile.PreparedProfile{}, fmt.Errorf("%w: fixture profile requires %s/%s", taskfault.ErrIdentityMismatch, fakeprovider.Provider, fakeprovider.Mode)
	}
	if request.RequestedConfig.Model != "" || request.RequestedConfig.Effort != "" || request.RequestedConfig.NativeTimeout != "" {
		return providerprofile.PreparedProfile{}, errors.New("fixture profile does not accept model, effort, or native timeout")
	}
	loaded, err := settings.Load(string(source))
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	providerExecutable, err := reference.Executable(loaded.Config.ProviderExecutable)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	providerConfig, err := reference.CanonicalFile(loaded.Config.ProviderConfig)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	configData, err := reference.ReadRegular(providerConfig, settings.MaxBytes)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	if taskdigest.ComputeSHA256(configData) != loaded.Config.ProviderConfigSHA256 {
		return providerprofile.PreparedProfile{}, errors.New("supervisor provider config digest mismatch")
	}
	providerConfigValue, err := fixtureconfig.Parse(configData)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	if providerConfigValue.TaskID != request.TaskID {
		return providerprofile.PreparedProfile{}, taskfault.ErrIdentityMismatch
	}
	predicateRef := evaluation.Predicate().Reference()
	plan := execution.Plan{
		Executable:  providerExecutable,
		Arguments:   append([]string{providerConfig}, providerConfigValue.Argv...),
		Directory:   request.CanonicalCwd,
		Environment: environment.Clone(loaded.Config.Environment),
		Predicate:   predicateRef,
	}
	effective := effectivepolicy.EffectiveConfig{Containment: "finite-fixture-process", Approval: "fixture-no-tools", Digest: taskdigest.ComputeSHA256(loaded.Raw)}
	return providerprofile.PreparedProfile{
		Plan:            plan,
		ObservedVersion: fixtureObservedVersion,
		Effective:       effective,
		Identity: func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
			return fixtureidentity.NewIdentityObserver(request.TaskID, expected, record)
		},
	}, nil
}
