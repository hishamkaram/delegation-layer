package gatewaycommand

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	guilocator "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/locator"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/childidentity"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/currentexec"
	gatewayfailure "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/failure"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/guicontrol"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/guiobserve"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/guisource"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/installation"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade/preparation"
	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/sourceconflict"
)

func (c invocation) upgrade(ctx context.Context, response gatewayreply.Response) (gatewayreply.Response, error) {
	if err := c.arguments.ValidateResumeRetainedCurrent(); err != nil {
		return response, err
	}
	if err := c.validateUpgradeInvocation(ctx); err != nil {
		return response, err
	}
	if c.arguments.GUIUpgradeRequest != "" {
		return c.upgradeGUIChild(ctx, response)
	}
	response.Upgrade = &gatewayreply.UpgradeObservation{Phase: "preview"}
	preview, err := c.dependencies.Client.PreviewProfileMigration(ctx, c.profile)
	response.Upgrade.Profile = preview
	if err != nil {
		return response, err
	}
	local, err := c.dependencies.Client.ProfileMigrationSource(ctx, c.profile)
	if err != nil {
		return response, err
	}
	executable, err := currentexec.Resolve(c.dependencies.Executable)
	if err != nil {
		return response, errors.Join(nativeupgrade.ErrInstallationMigrationRequired, err)
	}
	response.Upgrade.Native = gatewayreply.NativeInstallationObservation{SavedExecutable: local.DelegateExecutable, SelectedExecutable: executable, NativeRoot: local.DelegateRoot, Verification: "not_run"}
	if c.arguments.Preview {
		if c.arguments.ObservesGUIFacts() {
			return guiobserve.Read(ctx, c.dependencies, c.profile, c.arguments.ObserveProgress, local, executable, response)
		}
		return response, nil
	}
	if !c.arguments.AcceptExecutionPolicyRemoval {
		return response, deviceclient.ErrMigrationAcceptanceRequired
	}
	if c.arguments.ResumeRetainedCurrent {
		response.Upgrade.Native.SelectedExecutable = ""
		return guicontrol.Resume(ctx, c.dependencies, c.profile, c.arguments.AcceptExecutionPolicyRemoval, local, response)
	}
	if c.guiSource != nil && guisource.FromLocal(local) != *c.guiSource {
		return response, sourceconflict.NewSourceConflict(sourceconflict.ConflictCurrentSource, sourceconflict.ConflictSavedSourceChanged)
	}
	if !c.guiChild {
		if handled, reply, guiErr := guicontrol.Request(ctx, c.dependencies, c.profile, c.arguments.AcceptExecutionPolicyRemoval, local, executable, response); handled {
			return reply, guiErr
		}
	}
	install := installation.Installation{Profile: c.profile, Native: preparation.Preparation{Dependencies: c.dependencies, ExpectedOperation: c.expectedOperation, NoNewOperation: c.noNewNativeOperation}}
	return install.Run(ctx, local, executable, response)
}

func (c invocation) validateUpgradeInvocation(ctx context.Context) error {
	if c.arguments.Preview || c.dependencies.NativeMaintenance == nil {
		return nil
	}
	return c.dependencies.NativeMaintenance.ValidateUpgrade(ctx)
}

func (c invocation) upgradeGUIChild(parent context.Context, response gatewayreply.Response) (gatewayreply.Response, error) {
	if c.dependencies.NativeMaintenance == nil {
		return response, guiupgrade.ErrRecord
	}
	request, err := guilocator.Read(c.arguments.GUIUpgradeRequest, c.profile)
	if err != nil {
		return response, err
	}
	ctx, cancel := context.WithDeadline(parent, request.Deadline)
	defer cancel()
	if err = c.validateUpgradeInvocation(ctx); err != nil {
		return response, err
	}
	if err = c.childIdentity().Identity(request); err != nil {
		return response, err
	}
	control := c.dependencies.GUIUpgrade
	if control == nil {
		control, err = c.dependencies.ServiceSelection(c.profile).Native(request.SavedSource.Executable)
		if err != nil {
			return response, err
		}
	}
	claim, err := control.ClaimGUIUpgrade(ctx, request)
	if err != nil {
		return response, err
	}
	reply, result, operationErr := c.executeGUIUpgrade(ctx, request, response)
	closeErr := claim.Finish(result)
	if err = closeErr; err != nil {
		return reply, errors.Join(operationErr, err)
	}
	reply.GUIExitCode = &result.ExitCode
	return reply, nil
}

func (c invocation) executeGUIUpgrade(ctx context.Context, request guiupgrade.Request, response gatewayreply.Response) (gatewayreply.Response, guiupgrade.Result, error) {
	c.arguments.GUIUpgradeRequest = ""
	c.guiChild, c.guiSource, c.expectedOperation = true, &request.SavedSource, request.ExpectedOperation
	c.noNewNativeOperation = request.NoNewNativeOperation
	c.diagnostic = io.Discard
	reply := response
	operationErr := c.childIdentity().Validate(ctx, request)
	if operationErr == nil {
		reply, operationErr = c.upgrade(ctx, response)
	}
	if reply.Upgrade != nil {
		reply.Upgrade.RuntimePATHSource = request.PATHSource
	}
	code := 0
	if operationErr != nil {
		reply.Failure, reply.NextAction, code = gatewayfailure.Project(operationErr)
	}
	reply.SourceConflict = sourceconflict.ConflictDetail(operationErr)
	payload, encodeErr := json.Marshal(reply)
	operationErr = errors.Join(operationErr, encodeErr)
	result := guiupgrade.Result{Version: 1, Invocation: request.Invocation, ExitCode: code, Response: payload}
	if reply.Upgrade != nil {
		transition := reply.Upgrade.Supervisor
		result.OperationID, result.Phase, result.Pending = transition.OperationID, transition.Phase, transition.Pending
	}
	return reply, result, operationErr
}

func (c invocation) childIdentity() childidentity.Invocation {
	return childidentity.Invocation{Root: c.root, Profile: c.profile, Accepted: c.arguments.AcceptExecutionPolicyRemoval, Dependencies: c.dependencies}
}
