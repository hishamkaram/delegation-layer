package admission

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func SelectAutoProvider(options StaticOptions, root, rootID, taskID, cwd string, requested task.TaskConfig, brief []byte, intent policy.BudgetIntent) (string, error) {
	requested, err := task.ResolveRequestedPermission(requested)
	if err != nil {
		return "", err
	}
	providers := options.Catalog.Descriptions()
	var reasons []string
	considered := 0
	authenticationBlocked := true
	var supportedModes []string
	for _, description := range providers {
		supportedModes = append(supportedModes, description.SupportedModes...)
		if requested.Interactive && !slices.Contains(description.SupportedOptions, commonprovider.OptionInteractive) {
			continue
		}
		if !slices.Contains(description.SupportedModes, requested.Permission) {
			continue
		}
		considered++
		budget, err := policy.ResolveExecutionBudget(description.ID, requested.Budget, intent)
		if err != nil {
			return "", err
		}
		resolved := requested
		resolved.Budget = budget.String()
		request, err := BuildRequest(rootID, taskID, description.ID, cwd, resolved, brief, nil)
		if err != nil {
			return "", err
		}
		err = ValidateStatic(options, root, request)
		if err != nil {
			if !errors.Is(err, commonprovider.ErrAuthenticationBlocked) {
				authenticationBlocked = false
			}
			reasons = append(reasons, boundedSelectionReason(description.ID, err))
			continue
		}
		return description.ID, nil
	}
	if len(reasons) == 0 {
		slices.Sort(supportedModes)
		return "", errors.Join(errNoReadyProvider, &commonprovider.UnsupportedPermissionError{Provider: "auto", Requested: requested.Permission, Supported: slices.Compact(supportedModes)})
	}
	if considered > 0 && authenticationBlocked {
		return "", fmt.Errorf("%w: %w: %s", commonprovider.ErrAuthenticationBlocked, errNoReadyProvider, strings.Join(reasons, "; "))
	}
	return "", fmt.Errorf("%w: %s", errNoReadyProvider, strings.Join(reasons, "; "))
}
