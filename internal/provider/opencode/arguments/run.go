package arguments

import (
	"fmt"
	"path/filepath"
	"strings"

	oclaunch "github.com/hishamkaram/delegation-layer/internal/provider/opencode/launch"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/legacypermission"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/nativemode"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/outputcheck"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

const modelVariantSeparator = "#"

// runArguments constructs the non-interactive OpenCode command for the
// admitted dialect. The brief is delivered through the runner-owned stdin, so
// it is never copied into argv or into a persisted launch record. The ACP
// dialect launches `opencode acp` alone: the workspace, agent, model, effort
// and exact session travel in its protocol requests, and Plan.Directory owns
// the process directory. The run dialects accept the brief on stdin when no
// positional message is supplied.
func Run(request taskspec.TaskRecord, dialect oclaunch.Dialect) ([]string, error) {
	if err := validateRequest(request); err != nil {
		return nil, err
	}
	if dialect == oclaunch.ACP {
		if err := validatePriorSession(request); err != nil {
			return nil, err
		}
		return []string{"acp"}, nil
	}
	arguments := []string{"run", "--format", "json"}
	if dialect == oclaunch.NativeV2 {
		// A private server keeps native tool execution in the supervised tree.
		arguments = append(arguments, "--standalone")
	} else {
		arguments = append(arguments, "--dir", request.CanonicalCwd)
	}
	arguments = append(arguments, agentArguments(request.Mode, dialect.Native())...)
	model, err := modelArguments(request, dialect)
	if err != nil {
		return nil, err
	}
	arguments = append(arguments, model...)
	if request.Mode == oclaunch.ModeWorkspaceWrite {
		// OpenCode's native --auto approves actions not denied by the selected
		// build agent. It is part of the workspace-write request only.
		arguments = append(arguments, "--auto")
	}
	if err := validatePriorSession(request); err != nil {
		return nil, err
	}
	if prior := request.PriorSession; prior != nil {
		arguments = append(arguments, "--session", prior.ConversationID)
	}
	return arguments, nil
}

// validatePriorSession checks an exact continuation identity, when present.
func validatePriorSession(request taskspec.TaskRecord) error {
	prior := request.PriorSession
	if prior != nil && (prior.Provider != oclaunch.Provider || !outputcheck.ValidSessionID(prior.ConversationID) || recordid.ValidateTaskID(prior.PredecessorTaskID) != nil) {
		return fmt.Errorf("%w: invalid exact continuation identity", nativemode.ErrUnsupportedProfile)
	}
	return nil
}

func agentArguments(mode string, native bool) []string {
	switch mode {
	case oclaunch.ModeReadOnly:
		if native {
			return []string{"--agent", nativemode.ReadOnlyAgent}
		}
		return []string{"--agent", legacypermission.ReadOnlyAgent, "--pure"}
	case oclaunch.ModeWorkspaceWrite:
		if native {
			return []string{"--agent", nativemode.WorkspaceWriteAgent}
		}
		return []string{"--agent", legacypermission.WorkspaceWriteAgent, "--pure"}
	default:
		return nil
	}
}

func modelArguments(request taskspec.TaskRecord, dialect oclaunch.Dialect) ([]string, error) {
	if dialect == oclaunch.NativeV2 {
		return variantModelArguments(request.RequestedConfig.Model, request.RequestedConfig.Effort)
	}
	var arguments []string
	if request.RequestedConfig.Model != "" {
		arguments = append(arguments, "--model", request.RequestedConfig.Model)
	}
	if nativemode.ExplicitEffort(request.RequestedConfig.Effort) {
		arguments = append(arguments, "--variant", request.RequestedConfig.Effort)
	}
	return arguments, nil
}

// variantModelArguments selects a model variant the only way the current
// dialect accepts one: as the provider/model#variant value of --model.
func variantModelArguments(model, effort string) ([]string, error) {
	if !nativemode.ExplicitEffort(effort) {
		if model == "" {
			return nil, nil
		}
		return []string{"--model", model}, nil
	}
	if model == "" {
		return nil, fmt.Errorf("%w: OpenCode effort %q requires an explicit model; OpenCode selects a variant only as --model provider/model#variant", nativemode.ErrUnsupportedProfile, effort)
	}
	if strings.Contains(model, modelVariantSeparator) {
		return nil, fmt.Errorf("%w: OpenCode model %q already names a variant; omit effort %q or the model's #variant suffix", nativemode.ErrUnsupportedProfile, model, effort)
	}
	if strings.Contains(effort, modelVariantSeparator) {
		return nil, fmt.Errorf("%w: OpenCode effort %q must not contain %q", nativemode.ErrUnsupportedProfile, effort, modelVariantSeparator)
	}
	return []string{"--model", model + modelVariantSeparator + effort}, nil
}

func validateRequest(request taskspec.TaskRecord) error {
	if err := validateProviderMode(request); err != nil {
		return err
	}
	if err := validateRequestBounds(request); err != nil {
		return err
	}
	if err := validateWorkspacePath(request); err != nil {
		return err
	}
	if err := validateTaskIdentity(request); err != nil {
		return err
	}
	return validateModelOptions(request)
}

func validateProviderMode(request taskspec.TaskRecord) error {
	if request.Provider != oclaunch.Provider {
		return fmt.Errorf("%w: unsupported provider", nativemode.ErrUnsupportedProfile)
	}
	switch request.Mode {
	case oclaunch.ModeReadOnly, oclaunch.ModeWorkspaceWrite:
		if request.RequestedConfig.Permission != request.Mode {
			return fmt.Errorf("%w: requested permission does not match mode", nativemode.ErrUnsupportedProfile)
		}
		return nil
	default:
		return fmt.Errorf("%w: OpenCode requires a supported permission mode", nativemode.ErrUnsupportedProfile)
	}
}

func validateRequestBounds(request taskspec.TaskRecord) error {
	if request.RequestedConfig.NativeTimeout != "" {
		return fmt.Errorf("%w: OpenCode has no native timeout option", nativemode.ErrUnsupportedProfile)
	}
	if _, err := request.ExecutionBudget(); err != nil {
		return fmt.Errorf("%w: a valid finite or unlimited task budget is required: %w", nativemode.ErrUnsupportedProfile, err)
	}
	if request.BriefLength <= 0 || request.BriefLength > task.MaxBriefSize {
		return fmt.Errorf("%w: a finite brief is required", nativemode.ErrUnsupportedProfile)
	}
	return nil
}

func validateWorkspacePath(request taskspec.TaskRecord) error {
	if !filepath.IsAbs(request.CanonicalCwd) || filepath.Clean(request.CanonicalCwd) != request.CanonicalCwd {
		return fmt.Errorf("%w: workspace must be an absolute canonical path", nativemode.ErrUnsupportedProfile)
	}
	return nil
}

func validateTaskIdentity(request taskspec.TaskRecord) error {
	if err := recordid.ValidateTaskID(request.TaskID); err != nil {
		return fmt.Errorf("%w: %w", nativemode.ErrUnsupportedProfile, err)
	}
	return nil
}

func validateModelOptions(request taskspec.TaskRecord) error {
	if request.RequestedConfig.Model != "" && !validArgumentText(request.RequestedConfig.Model) {
		return fmt.Errorf("%w: model contains invalid characters", nativemode.ErrUnsupportedProfile)
	}
	if effort := request.RequestedConfig.Effort; nativemode.ExplicitEffort(effort) && !validArgumentText(effort) {
		return fmt.Errorf("%w: effort contains invalid characters", nativemode.ErrUnsupportedProfile)
	}
	return nil
}

func validArgumentText(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if character == 0 || character == '\n' || character == '\r' || character == '\t' {
			return false
		}
	}
	return true
}
