package managedconfig

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/configpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/socketpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/terminalcallback"
)

func ForResolution(base string, resolution pathcontext.Context, callbackRunner ...string) (string, error) {
	if len(callbackRunner) > 1 {
		return "", protocol.ErrConfiguration
	}
	if len(callbackRunner) == 1 && callbackRunner[0] != "" {
		if _, err := terminalcallback.Installed(filepath.Dir(base), callbackRunner[0]); err != nil {
			return "", err
		}
	}
	limit, ok := socketpath.Limit(resolution.OS)
	if !ok {
		return "", fmt.Errorf("%w: unsupported platform", protocol.ErrConfiguration)
	}
	socketPath := filepath.Join(base, "run", "pueue.sock")
	if len(socketPath) > limit {
		socketPath = CompactSocketPath(base)
	}
	data := YAML(base, socketPath, callbackRunner...)
	if _, err := configpath.Private([]byte(data), base, resolution); err != nil {
		return "", err
	}
	return data, nil
}

// CompactSocketPath is the one definition of the short endpoint the
// config selects when the run-directory socket would exceed the platform limit.
// Bootstrap residue detection and stale endpoint cleanup recognize the same path.
func CompactSocketPath(base string) string {
	return filepath.Join(base, "s")
}

func YAML(base, socketPath string, callbackRunner ...string) string {
	quote := strconv.Quote
	data := filepath.Join(base, "data")
	runtimeDirectory := filepath.Join(base, "run")
	callback := terminalcallback.Legacy(base)
	if len(callbackRunner) > 0 {
		callback = ""
		if callbackRunner[0] != "" {
			callback = terminalcallback.Command(filepath.Dir(base), callbackRunner[0])
		}
	}
	lines := []string{
		"client:",
		"  show_confirmation_questions: false",
		"shared:",
		"  pueue_directory: " + quote(data),
		"  runtime_directory: " + quote(runtimeDirectory),
		"  alias_file: " + quote(filepath.Join(base, "aliases.yml")),
		"  use_unix_socket: true",
		"  unix_socket_path: " + quote(socketPath),
		"  unix_socket_permissions: 448",
		"  pid_path: " + quote(filepath.Join(runtimeDirectory, "pueue.pid")),
		"  shared_secret_path: " + quote(filepath.Join(data, "shared_secret")),
		"daemon:",
		"  callback: " + quote(callback),
		"  shell_command:",
		"    - \"/bin/sh\"",
		"    - \"-c\"",
		"    - \"{{ pueue_command_string }}\"",
		"",
	}
	if callback == "" {
		lines = slices.DeleteFunc(lines, func(line string) bool { return strings.HasPrefix(line, "  callback:") })
	}
	return strings.Join(lines, "\n")
}
