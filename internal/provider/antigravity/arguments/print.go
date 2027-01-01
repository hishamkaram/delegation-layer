package arguments

import (
	"fmt"
	"time"

	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/nativemode"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// printArguments constructs the fixed stdin profile. It does not itself grant
// launch authority: executable, policy sources, environment,
// workspace, and state placement must be validated by the profile resolver.
func Print(request taskspec.TaskRecord) ([]string, error) {
	if err := validateRequest(request); err != nil {
		return nil, err
	}

	timeout, err := printTimeout(request)
	if err != nil {
		return nil, err
	}
	arguments := fixedPrintArguments(request, timeout)
	arguments = appendModelArguments(arguments, request)
	return appendConversationArguments(request, arguments)
}

func fixedPrintArguments(request taskspec.TaskRecord, timeout string) []string {
	return []string{
		"--sandbox", "--mode", nativemode.ForPermission(request.Mode), "--add-dir", request.CanonicalCwd, "--output-format", "json", "--input-format", "text",
		"--disable-slash-commands", "--print-timeout", timeout,
	}
}

func appendModelArguments(arguments []string, request taskspec.TaskRecord) []string {
	if model := request.RequestedConfig.Model; model != "" {
		arguments = append(arguments, "--model", model)
	}
	if effort := request.RequestedConfig.Effort; nativemode.ExplicitEffort(effort) {
		arguments = append(arguments, "--effort", effort)
	}
	return arguments
}

func appendConversationArguments(request taskspec.TaskRecord, arguments []string) ([]string, error) {
	id, err := conversation(request)
	if err != nil {
		return nil, err
	}
	if id != "" {
		arguments = append(arguments, "--conversation", id)
	}
	return arguments, nil
}

// unboundedPrintTimeout is agy's documented --print-timeout value that waits
// until the turn completes (agy 1.5.19 help: "0 waits until the turn
// completes (default 0s)"). An unlimited task budget with no native timeout
// maps to it; the guardian still owns stopping the scope.
const unboundedPrintTimeout = "0s"

// printTimeout maps the task budget to agy's print timeout. A finite budget
// bounds the turn and any native timeout; an unlimited budget has no
// enclosing bound, so an explicit positive native timeout is used as given.
func printTimeout(request taskspec.TaskRecord) (string, error) {
	budget, err := request.ExecutionBudget()
	if err != nil {
		return "", fmt.Errorf("%w: a valid finite or unlimited task budget is required: %w", agycontract.ErrUnsupportedProfile, err)
	}
	if request.RequestedConfig.NativeTimeout == "" {
		if duration, finite := budget.Finite(); finite {
			return duration.String(), nil
		}
		return unboundedPrintTimeout, nil
	}
	duration, err := time.ParseDuration(request.RequestedConfig.NativeTimeout)
	if err != nil || duration <= 0 || !budget.Encloses(duration) {
		return "", fmt.Errorf("%w: native timeout must fit within the task budget", agycontract.ErrUnsupportedProfile)
	}
	return duration.String(), nil
}
