package arguments

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/config"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	clargs "github.com/hishamkaram/delegation-layer/internal/provider/claude/arguments"
	clidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func ForPreparation(request taskspec.TaskRecord, revision ccrcontract.PreparationRevision) ([]string, string, error) {
	permission, err := permissionFor(request)
	if err != nil {
		return nil, "", err
	}
	if request.RequestedConfig.NativeTimeout != "" {
		return nil, "", providerpermission.ErrUnsupportedOption
	}
	args, err := launchPrefix(request, revision)
	if err != nil {
		return nil, "", err
	}
	args = append(args, "--print", "--permission-mode", permission, "--")
	args = append(args, protocolArguments(request.RequestedConfig.Interactive)...)
	if effort := request.RequestedConfig.Effort; effort != "" && effort != "default" {
		args = append(args, "--effort", effort)
	}
	args, err = appendSessionArgument(request, args)
	if err != nil {
		return nil, "", err
	}
	return args, permission, nil
}

// protocolArguments are Claude's own stream options, which CCR forwards.
func protocolArguments(interactive bool) []string {
	args := append(clargs.FormatArguments(interactive), clargs.PromptArguments(interactive)...)
	if interactive {
		args = append(args, clargs.GuidanceArguments()...)
	}
	return args
}

func permissionFor(request taskspec.TaskRecord) (string, error) {
	if request.Provider != ccrcontract.Provider || request.Mode != request.RequestedConfig.Permission {
		return "", fmt.Errorf("%w: ccr:print requires --model with a CCR alias and a matching permission", providerpermission.ErrUnsupportedOption)
	}
	switch request.Mode {
	case config.ModeReadOnly:
		return "plan", nil
	case config.ModeWorkspaceWrite:
		return "bypassPermissions", nil
	default:
		return "", providercontract.ErrProfileUnavailable
	}
}

func launchPrefix(request taskspec.TaskRecord, revision ccrcontract.PreparationRevision) ([]string, error) {
	prior := request.PriorSession
	if prior == nil {
		return modeledLaunchPrefix(request)
	}
	if prior.Provider != ccrcontract.Provider || recordid.ValidateTaskID(prior.PredecessorTaskID) != nil {
		return nil, taskfault.ErrIdentityMismatch
	}
	if revision == ccrcontract.ResumeRoutePreparation {
		// CCR retains the route selected by the exact session. Continue through
		// its dedicated restore path. Delegate does not reconstruct model or auth
		// flags from current configuration, which could rediscover a provider or
		// select first-party authentication instead of the recorded provider route.
		return []string{"launch", "--resume-route"}, nil
	}
	return modeledLaunchPrefix(request)
}

func modeledLaunchPrefix(request taskspec.TaskRecord) ([]string, error) {
	if request.RequestedConfig.Model == "" {
		return nil, fmt.Errorf("%w: ccr:print requires --model with a CCR alias", providerpermission.ErrUnsupportedOption)
	}
	return []string{"launch", "--model", request.RequestedConfig.Model, "--auth-mode", "provider-only"}, nil
}

func appendSessionArgument(request taskspec.TaskRecord, args []string) ([]string, error) {
	if prior := request.PriorSession; prior != nil {
		return append(args, "--resume", prior.ConversationID), nil
	}
	session, err := clidentity.FreshSessionID(request.RootID, request.TaskID)
	if err != nil {
		return nil, err
	}
	return append(args, "--session-id", session), nil
}
