package environment

import (
	"slices"
	"strings"

	clargs "github.com/hishamkaram/delegation-layer/internal/provider/claude/arguments"
)

// ForLaunch keeps the executable lookup scope separate from recorded launch values.
func ForLaunch(mode, permission string, interactive bool, scope, recordedEnvironment, recordedRoots []string) (Profile, error) {
	environmentValues := scope
	if recordedEnvironment != nil {
		environmentValues = recordedEnvironment
	}
	prepareEnvironmentFn := PrepareNative
	if permission == clargs.NativeHistoricalPermission(mode) || recordedEnvironment != nil {
		prepareEnvironmentFn = PrepareHistoricalNative
	}
	environment, err := prepareEnvironmentFn(environmentValues)
	if err != nil {
		return Profile{}, err
	}
	if interactive {
		environment.Values = slices.DeleteFunc(environment.Values, func(value string) bool { return strings.HasPrefix(value, "CLAUDE_CODE_SDK_READS_SESSION_STATE=") })
		environment.Values = append(environment.Values, "CLAUDE_CODE_SDK_READS_SESSION_STATE=1")
	}
	if len(recordedRoots) > 0 {
		environment.WritableRoots = slices.Clone(recordedRoots)
	}
	return environment, nil
}
