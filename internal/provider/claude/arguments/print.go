package arguments

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

const (
	profileSettings               = `{"disableAllHooks":true,"permissions":{"defaultMode":"dontAsk","disableBypassPermissionsMode":"disable"}}` + "\n"
	workspaceWriteProfileSettings = `{"disableAllHooks":true,"permissions":{"defaultMode":"acceptEdits","disableBypassPermissionsMode":"disable"}}` + "\n"
	EmptyMCPSettings              = `{"mcpServers":{}}` + "\n"
)

// printArguments declares Claude's native headless print plan. The shared
// runner delivers the brief over stdin and owns the process lifetime.
func PrintArguments(request taskspec.TaskRecord) ([]string, []launchfiles.InputFile, error) {
	return printArgumentsWithReadOnlyPermission(request, "plan")
}

func HistoricalNativePrintArguments(request taskspec.TaskRecord) ([]string, []launchfiles.InputFile, error) {
	permissionMode := "dontAsk"
	if request.Mode == clcontract.WorkspaceWriteMode {
		permissionMode = "acceptEdits"
	}
	return PrintArgumentsWithPermission(request, permissionMode)
}

func printArgumentsWithReadOnlyPermission(request taskspec.TaskRecord, readOnlyPermission string) ([]string, []launchfiles.InputFile, error) {
	permissionMode := readOnlyPermission
	if request.Mode == clcontract.WorkspaceWriteMode {
		permissionMode = "bypassPermissions"
	}
	return PrintArgumentsWithPermission(request, permissionMode)
}

func PrintArgumentsWithPermission(request taskspec.TaskRecord, permissionMode string) ([]string, []launchfiles.InputFile, error) {
	if err := ValidateRequest(request); err != nil {
		return nil, nil, err
	}
	if !NativePermissionAllowed(request.Mode, permissionMode) {
		return nil, nil, fmt.Errorf("%w: unsupported Claude native permission mode %q", clcontract.ErrUnsupportedProfile, permissionMode)
	}
	inputFormat, prompts := "text", "none"
	if request.RequestedConfig.Interactive {
		inputFormat, prompts = "stream-json", "host"
	}
	arguments := []string{
		"--print", "--input-format", inputFormat, "--output-format", "stream-json", "--verbose",
		"--permission-mode", permissionMode, "--permission-prompts", prompts,
	}
	if request.RequestedConfig.Interactive {
		arguments = append(arguments, "--permission-prompt-tool", "stdio")
	}
	arguments = appendModelArguments(arguments, request)
	return appendSessionArguments(request, arguments, nil)
}

func NativePermissionAllowed(mode, permissionMode string) bool {
	switch mode {
	case clcontract.Mode:
		return permissionMode == "plan" || permissionMode == "dontAsk"
	case clcontract.WorkspaceWriteMode:
		return permissionMode == "bypassPermissions" || permissionMode == "acceptEdits"
	default:
		return false
	}
}

func NativeDefaultPermission(mode string) string {
	switch mode {
	case clcontract.Mode:
		return "plan"
	case clcontract.WorkspaceWriteMode:
		return "bypassPermissions"
	default:
		return ""
	}
}

func NativeHistoricalPermission(mode string) string {
	switch mode {
	case clcontract.Mode:
		return "dontAsk"
	case clcontract.WorkspaceWriteMode:
		return "acceptEdits"
	default:
		return ""
	}
}

// legacyPrintArguments preserves the adapter-owned restrictions recorded by
// older Claude tasks. New admission uses printArguments above; this helper is
// selected only while reconstructing a historical profile.
func LegacyPrintArguments(request taskspec.TaskRecord) ([]string, []launchfiles.InputFile, error) {
	if err := ValidateRequest(request); err != nil {
		return nil, nil, err
	}
	tools := "Read,Glob,Grep"
	permissionMode := "dontAsk"
	settings := profileSettings
	if request.Mode == clcontract.WorkspaceWriteMode {
		tools = "Read,Edit,Write,Glob,Grep"
		permissionMode = "acceptEdits"
		settings = workspaceWriteProfileSettings
	}
	arguments := []string{
		"--print", "--input-format", "text", "--output-format", "stream-json", "--verbose",
		"--safe-mode", "--restricted", "--tools", tools, "--disallowedTools", "mcp__*",
		"--strict-mcp-config", "--mcp-config", "", "--settings", "", "--permission-mode", permissionMode,
		"--permission-prompts", "none", "--disable-slash-commands", "--no-chrome",
	}
	inputs := []launchfiles.InputFile{
		{Name: "claude-profile.json", ArgumentIndex: 16, Content: settings},
		{Name: "empty-mcp.json", ArgumentIndex: 14, Content: EmptyMCPSettings},
	}
	arguments = appendModelArguments(arguments, request)
	return appendSessionArguments(request, arguments, inputs)
}

func appendSessionArguments(request taskspec.TaskRecord, arguments []string, inputs []launchfiles.InputFile) ([]string, []launchfiles.InputFile, error) {
	if prior := request.PriorSession; prior != nil {
		if prior.Provider != clcontract.Provider || !clcontract.ValidSessionID(prior.ConversationID) || recordid.ValidateTaskID(prior.PredecessorTaskID) != nil {
			return nil, nil, fmt.Errorf("%w: invalid exact continuation identity", clcontract.ErrUnsupportedProfile)
		}
		return append(arguments, "--resume", prior.ConversationID), inputs, nil
	}
	sessionID, err := clidentity.FreshSessionID(request.RootID, request.TaskID)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: invalid fresh session identity: %w", clcontract.ErrUnsupportedProfile, err)
	}
	return append(arguments, "--session-id", sessionID), inputs, nil
}

func ValidateRequest(request taskspec.TaskRecord) error {
	validators := []func(taskspec.TaskRecord) error{
		validateRequestIdentity,
		validateRequestOptions,
		validateRequestBounds,
		validateRequestWorkspace,
		validateRequestIDs,
	}
	for _, validate := range validators {
		if err := validate(request); err != nil {
			return err
		}
	}
	return nil
}

func validateRequestIdentity(request taskspec.TaskRecord) error {
	if request.Provider != clcontract.Provider || (request.Mode != clcontract.Mode && request.Mode != clcontract.WorkspaceWriteMode) || request.RequestedConfig.Permission != request.Mode {
		return fmt.Errorf("%w: Claude does not support the requested permission mode", clcontract.ErrUnsupportedProfile)
	}
	return nil
}

func validateRequestOptions(request taskspec.TaskRecord) error {
	if request.RequestedConfig.NativeTimeout != "" {
		return fmt.Errorf("%w: Claude has no native timeout option", clcontract.ErrUnsupportedProfile)
	}
	if model := request.RequestedConfig.Model; model != "" && !validNativeOptionText(model) {
		return fmt.Errorf("%w: model contains invalid bounded text", clcontract.ErrUnsupportedProfile)
	}
	if effort := request.RequestedConfig.Effort; effort != "" && effort != "default" && !validNativeOptionText(effort) {
		return fmt.Errorf("%w: effort contains invalid bounded text", clcontract.ErrUnsupportedProfile)
	}
	return nil
}

func appendModelArguments(arguments []string, request taskspec.TaskRecord) []string {
	if model := request.RequestedConfig.Model; model != "" {
		arguments = append(arguments, "--model", model)
	}
	if effort := request.RequestedConfig.Effort; effort != "" && effort != "default" {
		arguments = append(arguments, "--effort", effort)
	}
	return arguments
}

func validNativeOptionText(value string) bool {
	if value == "" || len(value) > controlrecord.MaxControlRecordSize || strings.TrimSpace(value) != value || !utf8.ValidString(value) {
		return false
	}
	for _, character := range value {
		if character < 0x20 || character == 0x7f || character >= 0x80 && character <= 0x9f {
			return false
		}
	}
	return true
}

func validateRequestBounds(request taskspec.TaskRecord) error {
	if _, err := request.ExecutionBudget(); err != nil {
		return fmt.Errorf("%w: a valid finite or unlimited task budget is required: %w", clcontract.ErrUnsupportedProfile, err)
	}
	if request.BriefLength <= 0 || request.BriefLength > task.MaxBriefSize {
		return fmt.Errorf("%w: a finite brief is required", clcontract.ErrUnsupportedProfile)
	}
	return nil
}

func validateRequestWorkspace(request taskspec.TaskRecord) error {
	if !filepath.IsAbs(request.CanonicalCwd) || filepath.Clean(request.CanonicalCwd) != request.CanonicalCwd {
		return fmt.Errorf("%w: workspace must be an absolute canonical path", clcontract.ErrUnsupportedProfile)
	}
	return nil
}

func validateRequestIDs(request taskspec.TaskRecord) error {
	if err := recordid.ValidateRootID(request.RootID); err != nil {
		return fmt.Errorf("%w: %w", clcontract.ErrUnsupportedProfile, err)
	}
	if err := recordid.ValidateTaskID(request.TaskID); err != nil {
		return fmt.Errorf("%w: %w", clcontract.ErrUnsupportedProfile, err)
	}
	return nil
}
