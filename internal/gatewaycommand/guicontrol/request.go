package guicontrol

import (
	"context"
	"errors"
	"runtime"

	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/guiresult"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/guisource"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	guiresume "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/resume"
)

func Request(ctx context.Context, deps gatewayoptions.Dependencies, profile string, accepted bool, local deviceclient.LocalContextInfo, executable string, response gatewayreply.Response) (bool, gatewayreply.Response, error) {
	control := deps.GUIUpgrade
	if control == nil && runtime.GOOS != "darwin" {
		return false, response, nil
	}
	if deps.NativeMaintenance == nil {
		return true, response, errors.New("original Native upgrade invocation authority is unavailable")
	}
	if err := guisource.Guard(ctx, deps.Predicates, local.DelegateRoot, local.DelegateRootContext); err != nil {
		return true, response, err
	}
	if control == nil {
		manager, err := deps.ServiceSelection(profile).Native(local.DelegateExecutable)
		if err != nil {
			return true, response, err
		}
		control = manager
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return true, response, servicedef.ErrConfiguration
	}
	request := guiupgrade.Request{Profile: profile, Root: local.DelegateRoot, ExpectedRoot: local.DelegateRootContext, SavedSource: guisource.FromLocal(local), Executable: executable, Accepted: accepted, Deadline: deadline}
	result, err := control.RunGUIUpgrade(ctx, request)
	return guiresult.Finish(profile, result, response, err)
}

func Resume(ctx context.Context, deps gatewayoptions.Dependencies, profile string, accepted bool, local deviceclient.LocalContextInfo, response gatewayreply.Response) (gatewayreply.Response, error) {
	control := deps.GUIUpgradeResume
	if control == nil && runtime.GOOS != "darwin" {
		return response, guiresume.NewGUIUpgradeResumeRefusal(guiresume.GUIUpgradeResumeUnsupported)
	}
	if deps.NativeMaintenance == nil {
		return response, errors.New("original Native upgrade invocation authority is unavailable")
	}
	if err := guisource.Guard(ctx, deps.Predicates, local.DelegateRoot, local.DelegateRootContext); err != nil {
		return response, err
	}
	if control == nil {
		manager, err := deps.ServiceSelection(profile).Native(local.DelegateExecutable)
		if err != nil {
			return response, err
		}
		control = manager
	}
	result, err := control.ResumeRetainedGUIUpgradeCurrent(ctx, guiresume.GUIUpgradeResumeCurrentRequest{Profile: profile, Root: local.DelegateRoot, ExpectedRoot: local.DelegateRootContext, SavedSource: guisource.FromLocal(local), Accepted: accepted})
	_, reply, resultErr := guiresult.Finish(profile, result, response, err)
	return reply, resultErr
}
