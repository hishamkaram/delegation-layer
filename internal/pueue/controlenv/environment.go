package controlenv

import (
	"os"
	"runtime"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
)

func ForResolution(environment []string, resolution pathcontext.Context) []string {
	merged := append([]string(nil), ForCommand(environment)...)
	for _, value := range []struct {
		key   string
		value string
	}{
		{key: "HOME", value: resolution.Home},
		{key: "XDG_DATA_HOME", value: resolution.DataLocalDirectory},
		{key: "XDG_CONFIG_HOME", value: resolution.ConfigDirectory},
		{key: "XDG_RUNTIME_DIR", value: resolution.RuntimeDirectory},
	} {
		if resolution.OS != "linux" && value.key != "HOME" {
			continue
		}
		merged = replaceEnvironmentValue(merged, value.key, value.value)
	}
	return merged
}

func replaceEnvironmentValue(environment []string, key, value string) []string {
	entry := key + "=" + value
	for index, current := range environment {
		name, _, ok := strings.Cut(current, "=")
		if ok && name == key {
			environment[index] = entry
			return environment
		}
	}
	return append(environment, entry)
}

func ForCommand(environment []string) []string {
	if environment != nil {
		return environment
	}
	return Default()
}

// Default bounds the environment inherited by the pueue client.
// It is rebuilt for each invocation so HOME/XDG changes are observed by both
// resolution and the child process without carrying unrelated ambient state.
func Default() []string {
	return From(os.Environ())
}

// From applies the control allowlist to an explicit snapshot.
// An absent or empty input remains explicitly empty; it never inherits values.
func From(environment []string) []string {
	filtered := make([]string, 0, len(environment))
	for _, entry := range environment {
		key, _, ok := strings.Cut(entry, "=")
		if ok && defaultEnvironmentKey(key) {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

func defaultEnvironmentKey(key string) bool {
	switch key {
	case "HOME", "PATH", "USER", "LOGNAME", "SHELL", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "TMPDIR", "TMP", "TEMP", "__CF_USER_TEXT_ENCODING":
		return true
	case "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_RUNTIME_DIR":
		return runtime.GOOS == "linux"
	default:
		return buildEnvironmentKey(key)
	}
}
