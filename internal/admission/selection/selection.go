package selection

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
)

func SelectAutoProvider(options admissionstatic.StaticOptions, root, rootID, taskID, cwd string, requested taskrequest.TaskConfig, brief []byte, intent policy.BudgetIntent) (string, error) {
	requested, err := taskrequest.ResolveRequestedPermission(requested)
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
		if requested.Interactive && !slices.Contains(description.SupportedOptions, providercontract.OptionInteractive) {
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
		request, err := admissionrequest.BuildRequest(rootID, taskID, description.ID, cwd, resolved, brief, nil)
		if err != nil {
			return "", err
		}
		err = admissionstatic.ValidateStatic(options, root, request)
		if err != nil {
			if !errors.Is(err, providercontract.ErrAuthenticationBlocked) {
				authenticationBlocked = false
			}
			reasons = append(reasons, boundedSelectionReason(description.ID, err))
			continue
		}
		return description.ID, nil
	}
	if len(reasons) == 0 {
		slices.Sort(supportedModes)
		return "", errors.Join(errNoReadyProvider, &providerpermission.UnsupportedPermissionError{Provider: "auto", Requested: requested.Permission, Supported: slices.Compact(supportedModes)})
	}
	if considered > 0 && authenticationBlocked {
		return "", fmt.Errorf("%w: %w: %s", providercontract.ErrAuthenticationBlocked, errNoReadyProvider, strings.Join(reasons, "; "))
	}
	return "", fmt.Errorf("%w: %s", errNoReadyProvider, strings.Join(reasons, "; "))
}
