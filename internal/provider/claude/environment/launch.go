package environment

import (
	"slices"
	"strings"

	clargs "github.com/hishamkaram/delegation-layer/internal/provider/claude/arguments"
)

// sessionStateSettings each ask Claude to report when a session is running or
// idle, which every interactive contract reads. Claude 2.1.280 stays silent with
// the first one alone.
func sessionStateSettings() []string {
	return []string{"CLAUDE_CODE_SDK_READS_SESSION_STATE=1", "CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1"}
}

// WithSessionState adds the settings to a launch. A saved task keeps the ones
// that it recorded, because its launch is rebuilt exactly; recorded is nil for a
// fresh launch.
func WithSessionState(values, recorded []string) []string {
	values = slices.Clone(values)
	for _, setting := range sessionStateSettings() {
		key, _, _ := strings.Cut(setting, "=")
		values = slices.DeleteFunc(values, func(value string) bool { return strings.HasPrefix(value, key+"=") })
		if recorded == nil || slices.Contains(recorded, setting) {
			values = append(values, setting)
		}
	}
	return values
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
		environment.Values = WithSessionState(environment.Values, recordedEnvironment)
	}
	if len(recordedRoots) > 0 {
		environment.WritableRoots = slices.Clone(recordedRoots)
	}
	return environment, nil
}
