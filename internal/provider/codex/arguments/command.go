package arguments

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/reviewtarget"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// execArguments reserves the task-owned output path and places exec-only
// options before the resume subcommand. The finite brief is always stdin.
func ExecArguments(request taskspec.TaskRecord) ([]string, int, error) {
	return ExecArgumentsForProfile(request, true, true)
}

func LegacyExecArguments(request taskspec.TaskRecord) ([]string, int, error) {
	return ExecArgumentsForProfile(request, false, false)
}

func ExecArgumentsForProfile(request taskspec.TaskRecord, native, skipGitCheck bool) ([]string, int, error) {
	if err := validateRequest(request); err != nil {
		return nil, 0, err
	}
	arguments := []string{"exec", "--json", "--color", "never"}
	mode := request.Mode
	if mode == cxcontract.UnrestrictedMode {
		if !native {
			return nil, 0, fmt.Errorf("%w: unrestricted requires native Codex profile", cxcontract.ErrUnsupportedProfile)
		}
	}
	mode = NativeSandboxMode(mode)
	if native {
		arguments = append(arguments, "--sandbox", mode, "-c", `approval_policy="never"`)
	} else {
		arguments = append(arguments,
			"--ignore-user-config", "--ignore-rules", "--strict-config",
			"--sandbox", request.Mode, "-c", `approval_policy="never"`, "-c", `approvals_reviewer="user"`, "-c", "allow_login_shell=false",
			"-c", "features.shell_snapshot=false", "-c", "features.shell_snapshot_v2=false", "-c", "features.apps=false",
			"-c", "features.hooks=false", "-c", "features.plugins=false", "-c", `cli_auth_credentials_store="file"`)
	}
	arguments = appendModelArguments(arguments, request)
	arguments = append(arguments, "--cd", request.CanonicalCwd, "--output-last-message", "")
	outputIndex := len(arguments) - 1
	if skipGitCheck {
		arguments = append(arguments, "--skip-git-repo-check")
	}
	if prior := request.PriorSession; prior != nil {
		if prior.Provider != cxcontract.Provider || !cxcontract.ValidThreadID(prior.ConversationID) || recordid.ValidateTaskID(prior.PredecessorTaskID) != nil {
			return nil, 0, fmt.Errorf("%w: invalid exact continuation identity", cxcontract.ErrUnsupportedProfile)
		}
		arguments = append(arguments, "resume", prior.ConversationID)
	}
	return append(arguments, "-"), outputIndex, nil
}

func NativeSandboxMode(mode string) string {
	if mode == cxcontract.UnrestrictedMode {
		return "danger-full-access"
	}
	return mode
}

// NativeEffort returns the effort Codex must be told, or the empty string when
// its own default applies.
func NativeEffort(requested string) string {
	if requested == "default" {
		return ""
	}
	return requested
}

func ReviewArguments(request taskspec.TaskRecord) ([]string, int, error) {
	if err := validateReviewRequest(request); err != nil {
		return nil, 0, err
	}
	// The review subcommand does not accept the ordinary exec sandbox, cwd,
	// color, or output-file flags, and by itself it runs commands under the
	// user's configured sandbox. Delegate sets the read-only sandbox through
	// configuration, supplies cwd through exec.Cmd.Dir and consumes JSONL
	// stdout directly. The explicit target selects Codex's built-in review
	// request, so no prompt argument is appended: Codex rejects a prompt when
	// --uncommitted, --base, or --commit is present.
	arguments := []string{"exec", "--json", "--ephemeral", "-c", `approval_policy="never"`, "-c", fmt.Sprintf("sandbox_mode=%q", cxcontract.Mode)}
	arguments = appendModelArguments(arguments, request)
	arguments = append(arguments, "review")
	switch request.RequestedConfig.ReviewTarget.Kind {
	case reviewtarget.ReviewTargetUncommitted:
		arguments = append(arguments, "--uncommitted")
	case reviewtarget.ReviewTargetBase:
		arguments = append(arguments, "--base", request.RequestedConfig.ReviewTarget.Value)
	case reviewtarget.ReviewTargetCommit:
		arguments = append(arguments, "--commit", request.RequestedConfig.ReviewTarget.Value)
	}
	return arguments, -1, nil
}

func validateReviewRequest(request taskspec.TaskRecord) error {
	if request.Provider != cxcontract.ReviewProvider || request.Mode != cxcontract.Mode || request.RequestedConfig.Permission != cxcontract.Mode {
		return fmt.Errorf("%w: Codex review is read-only", cxcontract.ErrUnsupportedProfile)
	}
	if request.RequestedConfig.Interactive || request.PriorSession != nil {
		return fmt.Errorf("%w: Codex review does not support interaction or continuation", cxcontract.ErrUnsupportedProfile)
	}
	if request.RequestedConfig.NativeTimeout != "" {
		return fmt.Errorf("%w: Codex review has no native timeout option", cxcontract.ErrUnsupportedProfile)
	}
	if err := reviewtarget.ValidateReviewTarget(request.RequestedConfig.ReviewTarget); err != nil {
		return fmt.Errorf("%w: %w", cxcontract.ErrUnsupportedProfile, err)
	}
	if request.RequestedConfig.ReviewTarget == nil {
		return fmt.Errorf("%w: a review target is required", cxcontract.ErrUnsupportedProfile)
	}
	if model := request.RequestedConfig.Model; model != "" && !validNativeOptionText(model) {
		return fmt.Errorf("%w: model contains invalid bounded text", cxcontract.ErrUnsupportedProfile)
	}
	if effort := request.RequestedConfig.Effort; effort != "" && effort != "default" && !validNativeOptionText(effort) {
		return fmt.Errorf("%w: effort contains invalid bounded text", cxcontract.ErrUnsupportedProfile)
	}
	return validateRequestBoundsAndWorkspace(request)
}

func validateRequestBoundsAndWorkspace(request taskspec.TaskRecord) error {
	if _, err := request.ExecutionBudget(); err != nil {
		return fmt.Errorf("%w: a valid finite or unlimited task budget is required: %w", cxcontract.ErrUnsupportedProfile, err)
	}
	if request.BriefLength <= 0 || request.BriefLength > task.MaxBriefSize {
		return fmt.Errorf("%w: a finite brief is required", cxcontract.ErrUnsupportedProfile)
	}
	if !filepath.IsAbs(request.CanonicalCwd) || filepath.Clean(request.CanonicalCwd) != request.CanonicalCwd {
		return fmt.Errorf("%w: workspace must be an absolute canonical path", cxcontract.ErrUnsupportedProfile)
	}
	return recordid.ValidateTaskID(request.TaskID)
}

func validateRequest(request taskspec.TaskRecord) error {
	validators := []func(taskspec.TaskRecord) error{
		validateRequestIdentity,
		validateRequestOptions,
		validateRequestBounds,
		validateRequestWorkspace,
		validateRequestTaskID,
	}
	for _, validate := range validators {
		if err := validate(request); err != nil {
			return err
		}
	}
	return nil
}

func validateRequestIdentity(request taskspec.TaskRecord) error {
	if request.Provider != cxcontract.Provider || (request.Mode != cxcontract.Mode && request.Mode != cxcontract.WorkspaceWriteMode && request.Mode != cxcontract.UnrestrictedMode) || request.RequestedConfig.Permission != request.Mode {
		return fmt.Errorf("%w: Codex does not support the requested permission mode", cxcontract.ErrUnsupportedProfile)
	}
	return nil
}

func validateRequestOptions(request taskspec.TaskRecord) error {
	if request.RequestedConfig.NativeTimeout != "" {
		return fmt.Errorf("%w: Codex has no native timeout option", cxcontract.ErrUnsupportedProfile)
	}
	if model := request.RequestedConfig.Model; model != "" && !validNativeOptionText(model) {
		return fmt.Errorf("%w: model contains invalid bounded text", cxcontract.ErrUnsupportedProfile)
	}
	if effort := request.RequestedConfig.Effort; effort != "" && effort != "default" && !validNativeOptionText(effort) {
		return fmt.Errorf("%w: effort contains invalid bounded text", cxcontract.ErrUnsupportedProfile)
	}
	return nil
}

func validateRequestBounds(request taskspec.TaskRecord) error {
	if _, err := request.ExecutionBudget(); err != nil {
		return fmt.Errorf("%w: a valid finite or unlimited task budget is required: %w", cxcontract.ErrUnsupportedProfile, err)
	}
	if request.BriefLength <= 0 || request.BriefLength > task.MaxBriefSize {
		return fmt.Errorf("%w: a finite brief is required", cxcontract.ErrUnsupportedProfile)
	}
	return nil
}

func validateRequestWorkspace(request taskspec.TaskRecord) error {
	if !filepath.IsAbs(request.CanonicalCwd) || filepath.Clean(request.CanonicalCwd) != request.CanonicalCwd {
		return fmt.Errorf("%w: workspace must be an absolute canonical path", cxcontract.ErrUnsupportedProfile)
	}
	return nil
}

func validateRequestTaskID(request taskspec.TaskRecord) error {
	if err := recordid.ValidateTaskID(request.TaskID); err != nil {
		return fmt.Errorf("%w: %w", cxcontract.ErrUnsupportedProfile, err)
	}
	return nil
}

func appendModelArguments(arguments []string, request taskspec.TaskRecord) []string {
	if model := request.RequestedConfig.Model; model != "" {
		arguments = append(arguments, "--model", model)
	}
	if effort := NativeEffort(request.RequestedConfig.Effort); effort != "" {
		arguments = append(arguments, "-c", "model_reasoning_effort="+strconv.Quote(effort))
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
