package environment

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/config"
	clenv "github.com/hishamkaram/delegation-layer/internal/provider/claude/environment"
)

func Native(values []string) ([]string, []string, error) {
	environment, roots, err := clenv.NativeEnvironment(values)
	if err != nil {
		return nil, nil, err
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
