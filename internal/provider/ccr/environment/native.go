package environment

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/config"
	clenv "github.com/hishamkaram/delegation-layer/internal/provider/claude/environment"
)

// Native returns the launch environment and the writable roots of a fresh task.
func Native(values []string, interactive bool) ([]string, []string, error) {
	return forLaunch(values, nil, interactive)
}

// Recorded rebuilds the launch environment that a saved task recorded, and the
// writable roots that follow from it.
func Recorded(values []string, interactive bool) ([]string, []string, error) {
	return forLaunch(values, values, interactive)
}

func forLaunch(values, recorded []string, interactive bool) ([]string, []string, error) {
	environment, roots, err := clenv.NativeEnvironment(values)
	if err != nil {
		return nil, nil, err
	}
	if interactive {
		environment = clenv.WithSessionState(environment, recorded)
	}
	entries := make(map[string]string)
	for _, entry := range environment {
		key, value, _ := strings.Cut(entry, "=")
		entries[key] = value
	}
	data := entries["XDG_DATA_HOME"]
	if data == "" {
		data = filepath.Join(entries["HOME"], ".local", "share")
	}
	root, err := config.CanonicalizePath(filepath.Join(data, "claude-code-router"))
	if err != nil {
		return nil, nil, err
	}
	roots = append(roots, root)
	slices.Sort(roots)
	return environment, slices.Compact(roots), nil
}
