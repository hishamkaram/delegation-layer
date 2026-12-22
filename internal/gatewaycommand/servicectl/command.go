package servicectl

import (
	"context"
	"errors"
	"time"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/managerstate"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
)

func PublicError(err error) (failure, next string, exitCode int, matched bool) {
	for _, code := range diagnostic.Codes(err) {
		if code.IsStateFailure() {
			return string(code), "stop_and_report", 1, true
		}
	}
	switch {
	case prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, activation.ErrConflict) }):
		return "installation_upgrade_pending", "inspect_upgrade_status", 3, true
	case servicefault.IsPending(err):
		return "gateway_stop_pending", "inspect_same_profile", 3, true
	case errors.Is(err, servicefault.ErrGUIRequired):
		return "gateway_gui_session_required", "check_user_gui_session", 1, true
	case errors.Is(err, servicefault.ErrServiceChanged):
		return "gateway_service_changed", "retry_same_profile", 1, true
	case errors.Is(err, servicefault.ErrManagerCacheStale):
		return "gateway_service_cache_stale", "retry_service_stop", 1, true
	case errors.Is(err, servicedef.ErrForeignService):
		return "gateway_service_changed", "stop_and_report", 1, true
	case errors.Is(err, servicefault.ErrManager):
		return "gateway_service_manager_failed", "inspect_user_service_manager", 1, true
	default:
		return "", "", 0, false
	}
}

// Service manages only this profile's connector registration. Its stop result
// does not describe the lifetime of Delegate-owned tasks.
type Service interface {
	Install(context.Context) (managerstate.Status, error)
	Start(context.Context) (managerstate.Status, error)
	Stop(context.Context) (managerstate.Status, error)
	Status(context.Context) (managerstate.Status, error)
	Uninstall(context.Context) (managerstate.Status, error)
}

// ServiceFactory composes the selected OS manager at the command boundary.
type ServiceFactory interface {
	Open(profile, executable string) (Service, error)
}

func (c Selection) Open(executable string) (Service, error) {
	if c.Services != nil {
		return c.Services.Open(c.Profile.Directory, executable)
	}
	return c.Native(executable)
}

func (c Selection) Run(ctx context.Context, action string, response gatewayreply.Response) (gatewayreply.Response, error) {
	local, err := c.Profile.Client.ProfileMigrationSource(ctx, c.Profile.Directory)
	if err != nil {
		return response, err
	}
	if action == "install" || action == "start" {
		if err = selectedprofile.CheckStart(local.DelegateRoot); err != nil {
			return response, err
		}
		if _, err = c.Profile.Inspect(ctx); err != nil {
			return response, err
		}
	}
	manager, err := c.Open(local.DelegateExecutable)
	if err != nil {
		return response, err
	}
	bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var status managerstate.Status
	switch action {
	case "install":
		status, err = manager.Install(bounded)
	case "start":
		status, err = manager.Start(bounded)
	case "stop":
		status, err = manager.Stop(bounded)
	case "status":
		status, err = manager.Status(bounded)
	case "uninstall":
		status, err = manager.Uninstall(bounded)
	default:
		err = errors.New("unsupported_gateway_service_action")
	}
	response.Service = &status
	if err == nil && action == "status" {
		_, err = c.Profile.Inspect(ctx)
	}
	return response, err
}

func (c Selection) InstallAndStart(ctx context.Context, response gatewayreply.Response) (gatewayreply.Response, error) {
	local, err := c.Profile.Inspect(ctx)
	if err != nil {
		return response, err
	}
	if err = selectedprofile.CheckStart(local.DelegateRoot); err != nil {
		return response, err
	}
	manager, err := c.Open(local.DelegateExecutable)
	if err != nil {
		return response, err
	}
	bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	status, err := manager.Install(bounded)
	response.Service = &status
	if err != nil {
		return response, err
	}
	status, err = manager.Start(bounded)
	response.Service = &status
	return response, err
}
