package pathcontext

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Context contains only inputs to pinned pueue path resolution.
// Empty platform directories retain the upstream fallback; unknown OS fails.
type Context struct {
	OS                 string
	Home               string
	DataLocalDirectory string
	ConfigDirectory    string
	RuntimeDirectory   string
	Username           string
	// Cwd is the local process directory used for command execution. It is
	// intentionally not persisted as supervisor path-resolution state because
	// the original caller directory may be removed before recovery.
	Cwd string
}

// Current mirrors the supported Unix dirs defaults without
// changing HOME/XDG or consulting a developer's pueue configuration.
func Current() (Context, error) {
	return FromEnvironment(os.Environ())
}

func FromEnvironment(environment []string) (Context, error) {
	u, err := user.Current()
	if err != nil {
		return Context{}, fmt.Errorf("%w: determine current user: %w", protocol.ErrConfiguration, err)
	}
	home := Value(environment, "HOME")
	if home == "" {
		home = u.HomeDir
	}
	home = filepath.Clean(home)
	cwd := ""
	if current, cwdErr := os.Getwd(); cwdErr == nil {
		cwd = filepath.Clean(current)
	}
	r := Context{OS: runtime.GOOS, Home: home, Username: u.Username, Cwd: cwd}
	switch runtime.GOOS {
	case "darwin":
		r.DataLocalDirectory = filepath.Join(home, "Library", "Application Support")
		r.ConfigDirectory = r.DataLocalDirectory
	case "linux":
		r.DataLocalDirectory = absoluteEnvironmentOr(environment, "XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
		r.ConfigDirectory = absoluteEnvironmentOr(environment, "XDG_CONFIG_HOME", filepath.Join(home, ".config"))
		r.RuntimeDirectory = absoluteEnvironmentOr(environment, "XDG_RUNTIME_DIR", "")
	default:
		return Context{}, fmt.Errorf("%w: unsupported platform", protocol.ErrConfiguration)
	}
	return r, nil
}

func FromBinding(binding supervisorref.SupervisorRef) (Context, bool, error) {
	if binding.ResolutionOS == "" {
		return Context{}, false, nil
	}
	resolution := Context{
		OS:                 binding.ResolutionOS,
		Home:               binding.ResolutionHome,
		DataLocalDirectory: binding.ResolutionDataLocal,
		ConfigDirectory:    binding.ResolutionConfig,
		RuntimeDirectory:   binding.ResolutionRuntime,
		Username:           binding.ResolutionUsername,
	}
	if err := Validate(resolution); err != nil {
		return Context{}, false, err
	}
	return resolution, true, nil
}

func SetBinding(binding *supervisorref.SupervisorRef, resolution Context) {
	binding.ResolutionOS = resolution.OS
	binding.ResolutionHome = cleanResolutionPath(resolution.Home)
	binding.ResolutionDataLocal = cleanResolutionPath(resolution.DataLocalDirectory)
	binding.ResolutionConfig = cleanResolutionPath(resolution.ConfigDirectory)
	binding.ResolutionRuntime = cleanResolutionPath(resolution.RuntimeDirectory)
	binding.ResolutionUsername = resolution.Username
}

func absoluteEnvironmentOr(environment []string, key, fallback string) string {
	if v := Value(environment, key); filepath.IsAbs(v) {
		return filepath.Clean(v)
	}
	return cleanResolutionPath(fallback)
}

func cleanResolutionPath(value string) string {
	if value == "" {
		return ""
	}
	return filepath.Clean(value)
}

func Value(environment []string, key string) string {
	for index := len(environment) - 1; index >= 0; index-- {
		name, value, ok := strings.Cut(environment[index], "=")
		if ok && name == key {
			return value
		}
	}
	return ""
}

func Validate(r Context) error {
	for _, p := range []string{r.Home, r.DataLocalDirectory, r.ConfigDirectory, r.RuntimeDirectory, r.Cwd} {
		if p != "" && (!filepath.IsAbs(p) || strings.ContainsRune(p, 0)) {
			return fmt.Errorf("%w: resolution context path must be absolute", protocol.ErrConfiguration)
		}
	}
	return nil
}

func Same(resolution, current Context) bool {
	return resolution.OS == current.OS &&
		resolution.Home == current.Home &&
		resolution.DataLocalDirectory == current.DataLocalDirectory &&
		resolution.ConfigDirectory == current.ConfigDirectory &&
		resolution.RuntimeDirectory == current.RuntimeDirectory &&
		resolution.Username == current.Username
}
