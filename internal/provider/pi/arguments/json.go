package arguments

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// jsonArguments constructs the direct Pi invocation. The brief is kept on the
// execution core's stdin: in JSON mode Pi consumes it as the initial prompt, and
// an interactive task sends it as an RPC command instead. Session continuation is bound to one exact ID rather
// than Pi's "most recent" shorthand.
func jsonArguments(request taskspec.TaskRecord) ([]string, error) {
	return JsonArgumentsForProfile(request, true, true)
}

func LegacyJSONArguments(request taskspec.TaskRecord) ([]string, error) {
	return JsonArgumentsForProfile(request, false, false)
}

func JsonArgumentsForProfile(request taskspec.TaskRecord, native, currentNative bool) ([]string, error) {
	return JsonArgumentsForProfileWithSessionDir(request, native, currentNative, "")
}

func JsonArgumentsForProfileWithSessionDir(request taskspec.TaskRecord, native, currentNative bool, sessionDir string) ([]string, error) {
	if err := validateRequest(request); err != nil {
		return nil, err
	}
	if !native && request.Mode != picontract.ModeReadOnly {
		return nil, fmt.Errorf("%w: Pi legacy profile supports read-only only", picontract.ErrUnsupportedProfile)
	}
	arguments := []string{"--mode", outputMode(request)}
	if request.Mode == picontract.ModeReadOnly {
		arguments = append(arguments, "--tools", picontract.ReadOnlyTools)
	} else if native && currentNative {
		arguments = append(arguments, "--tools", picontract.WorkspaceWriteTools)
	}
	arguments = appendStartupControls(arguments, native, currentNative, request.Mode)
	var err error
	arguments, err = appendSessionDirectory(arguments, native, currentNative, request.Mode, sessionDir)
	if err != nil {
		return nil, err
	}
	if request.RequestedConfig.Model != "" {
		arguments = append(arguments, "--model", request.RequestedConfig.Model)
	}
	if effort := request.RequestedConfig.Effort; effort != "" && effort != "default" {
		arguments = append(arguments, "--thinking", effort)
	}
	if prior := request.PriorSession; prior != nil {
		if prior.Provider != picontract.Provider || !picontract.ValidSessionID(prior.ConversationID) || recordid.ValidateTaskID(prior.PredecessorTaskID) != nil {
			return nil, fmt.Errorf("%w: invalid exact continuation identity", picontract.ErrUnsupportedProfile)
		}
		arguments = append(arguments, "--session", prior.ConversationID)
	}
	return arguments, nil
}

// outputMode is the only launch difference of an interactive task.
func outputMode(request taskspec.TaskRecord) string {
	if request.RequestedConfig.Interactive {
		return "rpc"
	}
	return "json"
}

func appendSessionDirectory(arguments []string, native, currentNative bool, mode, sessionDir string) ([]string, error) {
	if native && currentNative && mode == picontract.ModeReadOnly && sessionDir != "" {
		return append(arguments, "--session-dir", sessionDir), nil
	}
	return arguments, nil
}

func appendStartupControls(arguments []string, native, currentNative bool, mode string) []string {
	if !native {
		// Extensions can replace built-in tools and run lifecycle hooks. A
		// missing configured package can also trigger installation during
		// startup, so offline mode is part of the historical read-only boundary.
		return append(arguments, "--no-extensions", "--offline")
	}
	if currentNative && mode == picontract.ModeReadOnly {
		// Native read-only tasks must not run ambient extensions. Extensions can
		// execute startup hooks and persist project state before the model gets
		// a chance to use the read-only tool allowlist.
		return append(arguments, "--no-extensions")
	}
	return arguments
}

// printArguments is kept as the conventional adapter-internal name used by
// the existing provider packages and focused plan tests.
func printArguments(request taskspec.TaskRecord) ([]string, error) {
	return jsonArguments(request)
}

func validateRequest(request taskspec.TaskRecord) error {
	if err := validateMode(request); err != nil {
		return err
	}
	if err := validateOptions(request); err != nil {
		return err
	}
	if err := validateBounds(request); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(request.TaskID); err != nil {
		return fmt.Errorf("%w: %w", picontract.ErrUnsupportedProfile, err)
	}
	return nil
}

func validateMode(request taskspec.TaskRecord) error {
	if request.Provider != picontract.Provider || !picontract.ValidMode(request.Mode) || request.RequestedConfig.Permission != request.Mode {
		return fmt.Errorf("%w: Pi requires an explicit supported permission mode", picontract.ErrUnsupportedProfile)
	}
	return nil
}

func validateOptions(request taskspec.TaskRecord) error {
	if request.RequestedConfig.NativeTimeout != "" {
		return fmt.Errorf("%w: Pi has no native timeout option", picontract.ErrUnsupportedProfile)
	}
	if request.RequestedConfig.Effort != "" && request.RequestedConfig.Effort != "default" && !validThinkingLevel(request.RequestedConfig.Effort) {
		return fmt.Errorf("%w: Pi thinking level must be a bounded, unpadded UTF-8 literal without controls or a leading dash", picontract.ErrUnsupportedProfile)
	}
	if strings.ContainsAny(request.RequestedConfig.Model, "\x00\r\n") || strings.TrimSpace(request.RequestedConfig.Model) != request.RequestedConfig.Model {
		return fmt.Errorf("%w: model must be a literal nonblank value", picontract.ErrUnsupportedProfile)
	}
	return nil
}

func validateBounds(request taskspec.TaskRecord) error {
	if _, err := request.ExecutionBudget(); err != nil {
		return fmt.Errorf("%w: a valid finite or unlimited task budget is required: %w", picontract.ErrUnsupportedProfile, err)
	}
	if request.BriefLength <= 0 || request.BriefLength > task.MaxBriefSize {
		return fmt.Errorf("%w: a finite brief is required", picontract.ErrUnsupportedProfile)
	}
	if !filepath.IsAbs(request.CanonicalCwd) || filepath.Clean(request.CanonicalCwd) != request.CanonicalCwd {
		return fmt.Errorf("%w: workspace must be an absolute canonical path", picontract.ErrUnsupportedProfile)
	}
	return nil
}

func validThinkingLevel(value string) bool {
	if value == "" || len(value) > controlrecord.MaxControlRecordSize || !utf8.ValidString(value) || strings.TrimSpace(value) != value || strings.HasPrefix(value, "-") {
		return false
	}
	for _, character := range value {
		if character < 0x20 || character == 0x7f || character >= 0x80 && character <= 0x9f {
			return false
		}
	}
	return true
}
