package location

import (
	"errors"
	"path/filepath"
	"runtime"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/envsnapshot"
)

// Resolve uses only the command's captured environment. The
// caller keeps the result in TeamCatalogPath for all later consumers.
func Resolve(path string, environment []string) (string, error) {
	if path != "" {
		return config.CanonicalizePath(path)
	}
	if environment == nil {
		return "", errors.New("team catalog resolution requires a captured environment")
	}
	value := func(key string) string { return envsnapshot.Value(environment, key) }
	var directory string
	switch runtime.GOOS {
	case "darwin", "ios":
		if value("HOME") != "" {
			directory = filepath.Join(value("HOME"), "Library", "Application Support")
		}
	case "windows":
		directory = value("AppData")
	case "plan9":
		if value("home") != "" {
			directory = filepath.Join(value("home"), "lib")
		}
	default:
		directory = value("XDG_CONFIG_HOME")
		if directory == "" && value("HOME") != "" {
			directory = filepath.Join(value("HOME"), ".config")
		}
	}
	if directory == "" || !filepath.IsAbs(directory) {
		return "", errors.New("captured user configuration directory is missing or relative; cannot locate Team catalog")
	}
	return config.CanonicalizePath(filepath.Join(directory, "delegation-layer-catalog", "teams.sqlite"))
}
