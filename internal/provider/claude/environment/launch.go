package environment

import (
	"slices"
	"strings"

	clargs "github.com/hishamkaram/delegation-layer/internal/provider/claude/arguments"
)

const sessionStateKey = "CLAUDE_CODE_SDK_READS_SESSION_STATE="

// WithSessionState asks Claude to report when a session is running or idle,
// which every interactive contract reads.
func WithSessionState(values []string) []string {
	values = slices.DeleteFunc(slices.Clone(values), func(value string) bool { return strings.HasPrefix(value, sessionStateKey) })
	return append(values, sessionStateKey+"1")
}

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
		environment.Values = WithSessionState(environment.Values)
	}
	if len(recordedRoots) > 0 {
		environment.WritableRoots = slices.Clone(recordedRoots)
	}
	return environment, nil
}
