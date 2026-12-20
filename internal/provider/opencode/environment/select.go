package environment

import (
	"fmt"
	"slices"

	providerenvironment "github.com/hishamkaram/delegation-layer/internal/provider/environment"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/legacypermission"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/nativemode"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Select(callerEnvironment []string, native bool, meta *taskmeta.MetaRecord) (Profile, error) {
	values := callerEnvironment
	if meta != nil {
		if recorded, ok := providerenvironment.RecordedEnvironment(*meta); ok {
			values = recorded
		}
	}
	environment, err := prepareProfileEnvironment(values, native)
	if err != nil {
		return Profile{}, err
	}
	if meta != nil && meta.EffectiveConfig.Policy != nil {
		// The runner restores a historical task environment before invoking
		// reconstruction. Its recorded roots remain authoritative for matching.
		environment.WritableRoots = slices.Clone(meta.EffectiveConfig.Policy.WritableRoots)
	}
	return environment, nil
}

func ForLaunch(request taskspec.TaskRecord, environment Profile, native bool, meta *taskmeta.MetaRecord) ([]string, error) {
	if native {
		return slices.Clone(environment.Values), nil
	}
	if meta != nil {
		if recorded, ok := providerenvironment.RecordedEnvironment(*meta); ok {
			return recorded, nil
		}
	}
	launchEnvironment, err := legacypermission.Environment(slices.Clone(environment.Values), request.Mode, request.CanonicalCwd)
	if err != nil {
		return nil, fmt.Errorf("%w: environment policy: %w", nativemode.ErrUnsupportedProfile, err)
	}
	return launchEnvironment, nil
}
