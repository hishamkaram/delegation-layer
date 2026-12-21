package terminalcallback

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/commandline"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

const runnerName = "delegate-terminal-event-v1"

// RunnerPath is the stable state-root helper path invoked
// by Pueue's private terminal callback. The helper protocol is deliberately
// versioned so future incompatible changes require an explicit config
// migration rather than silently changing a live daemon callback.
func RunnerPath(stateRoot string) string {
	return filepath.Join(stateRoot, privatepath.SupervisorDirectory, runnerName)
}

func Legacy(base string) string {
	return Command(filepath.Dir(base), filepath.Join(base, runnerName))
}

func Command(stateRoot, runner string) string {
	return commandline.Command(runner, "--terminal-event", "--root", stateRoot,
		"--pueue-id", "{{id}}", "--exit-code", "{{exit_code}}")
}

// Installed keeps the selected path spelling. In
// particular, versioned installation links are not resolved into another path.
func Installed(stateRoot, runner string) (string, error) {
	if !filepath.IsAbs(runner) || filepath.Clean(runner) != runner || strings.ContainsRune(runner, 0) {
		return "", protocol.ErrConfiguration
	}
	return Command(stateRoot, runner), nil
}

func Runner(base string, callback *string) (string, bool) {
	if callback == nil {
		return "", false
	}
	suffix := " " + commandline.Command("--terminal-event", "--root", filepath.Dir(base),
		"--pueue-id", "{{id}}", "--exit-code", "{{exit_code}}")
	if !strings.HasSuffix(*callback, suffix) {
		return "", false
	}
	runner := strings.TrimSuffix(*callback, suffix)
	if len(runner) >= 2 && runner[0] == '\'' && runner[len(runner)-1] == '\'' {
		runner = runner[1 : len(runner)-1]
		runner = strings.ReplaceAll(runner, "'\\''", "'")
		runner = strings.ReplaceAll(runner, "'\\!'", "!")
	}
	expected, err := Installed(filepath.Dir(base), runner)
	return runner, err == nil && expected == *callback
}

func Configured(base string, callback *string) bool {
	_, configured := Runner(base, callback)
	return configured
}

func Matches(base string, callback *string, binding supervisorref.SupervisorRef) bool {
	if binding.ExecutableIdentity == "" {
		return callback != nil && *callback == Legacy(base)
	}
	runner, configured := Runner(base, callback)
	return binding.ExecutableIdentity == execidentity.ExecutableIdentityInstalledPathV1 && configured &&
		runner != filepath.Join(base, runnerName)
}

func Succeeded(exitCode string) (bool, error) {
	if exitCode == "0" {
		return true, nil
	}
	if exitCode == "None" {
		return false, nil
	}
	parsed, err := strconv.ParseInt(exitCode, 10, 32)
	if err != nil || strconv.FormatInt(parsed, 10) != exitCode || parsed == 0 {
		return false, protocol.ErrConfiguration
	}
	return false, nil
}
