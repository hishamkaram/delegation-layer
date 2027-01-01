package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/activityview"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/observationdiag"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecli"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/retiredadmission"
	"github.com/hishamkaram/delegation-layer/internal/app/remoteinteraction"
	"github.com/hishamkaram/delegation-layer/internal/app/remotepassive"
	"github.com/hishamkaram/delegation-layer/internal/app/remoteview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/storeaccess"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/remoteadmit"
)

func remoteFeature(deps Dependencies) remotecommands.Client {
	adapter := remoteLocalAdapter{deps: deps}
	return remotecommands.Client{Stores: adapter, Local: adapter, Envelopes: remoteview.Inspector{}}
}

type remoteLocalAdapter struct{ deps Dependencies }

func (a remoteLocalAdapter) Open(ctx context.Context, root string, create bool, pin *taskdir.RootPin) (*taskdir.Store, error) {
	deps := a.deps.storeDependencies()
	if pin != nil {
		deps.remoteRootPin = pin
	}
	return openStoreContext(ctx, root, deps, create)
}

func (a remoteLocalAdapter) Read(ctx context.Context, root string, expected *taskdir.RootPin) (*taskdir.ReadOnlyStore, error) {
	return storeaccess.ReadRemote(ctx, root, a.deps.storeDependencies().registry(), expected)
}

func (a remoteLocalAdapter) Probe(ctx context.Context, pin taskdir.RootPin, request remoteprotocol.Request, response remoteprotocol.Response) remoteprotocol.Response {
	deps := a.deps
	deps.remoteRootPin = &pin
	result := preflightContext(ctx, Arguments{Values: commandinput.Values{Command: "preflight", Root: response.Identity.Root, Provider: request.Provider, Cwd: request.Cwd, Config: taskrequest.TaskConfig{Permission: "read-only", Budget: inspectioncontract.AdmissionTimeout.String()}}}, deps)
	return remoteview.Encode(response, result.response, result.err)
}

func (a remoteLocalAdapter) Admit(ctx context.Context, pin taskdir.RootPin, request remoteprotocol.Request, binding *taskremote.RemoteBinding, response remoteprotocol.Response) remoteprotocol.Response {
	deps := a.deps
	deps.remoteRootPin = &pin
	result := dispatchRemoteAdmission(ctx, request, binding, deps)
	if result.err != nil {
		client := remoteFeature(deps)
		retained, retired, retireErr := (retiredadmission.Proof{Stores: client.Stores, Local: client.Local}).Admit(ctx, pin, request, response, result.err)
		if retired && retireErr == nil {
			return retained
		}
		if retireErr != nil {
			result.err = errors.Join(result.err, retireErr)
		}
	}
	response = remoteTaskReply(ctx, response, result.response, result.err, deps)
	response.TaskRecord = result.response.TaskRecord
	if request.Operation == remoteprotocol.Reconcile && response.TaskRecord == "not_created" {
		response.TaskRecord = "unknown"
	}
	if prooferr.DecisionIs(result.err, task.ErrRequestConflict) {
		response.Failure = remoteprotocol.FailureResponse("request_conflict", result.err)
	}
	if result.response.TaskRecord == "created" {
		response.Existing = true
		response.RequestSHA256 = binding.IntentSHA256
	}
	return response
}

func (a remoteLocalAdapter) Observe(ctx context.Context, pin taskdir.RootPin, request remoteprotocol.Request, response remoteprotocol.Response, passive bool) remoteprotocol.Response {
	deps := a.deps
	deps.remoteRootPin = &pin
	if passive {
		return remotepassive.Observe(ctx, request, response, deps.remoteRootPin, (remoteLocalAdapter{deps: deps}).Read, deps.ReportDiagnostic)
	}
	return controlRemote(ctx, request, response, deps)
}

// remoteTaskReply encodes what this device answers about one task. The origin
// keeps only the newest answer, so each one says what the task is doing.
func remoteTaskReply(ctx context.Context, response remoteprotocol.Response, envelope controlresponse.Envelope, cause error, deps Dependencies) remoteprotocol.Response {
	exists := envelope.TaskRecord == "" || envelope.TaskRecord == "created"
	if exists && envelope.TaskID != "" && envelope.Activity == nil {
		envelope.Activity = observeActivity(ctx, response.Identity.Root, envelope.RootID, envelope.TaskID, deps)
	}
	return remoteview.Encode(response, envelope, cause)
}

func observeActivity(ctx context.Context, root, rootID, id string, deps Dependencies) *activity.State {
	reader, err := storeaccess.ReadAgain(ctx, root, rootID, deps.storeDependencies().registry(), deps.remoteRootPin)
	if err != nil {
		observationdiag.Report(deps.ReportDiagnostic, fmt.Errorf("delegate: task activity observation deferred: %w", err))
		return nil
	}
	state := activityview.Observe(ctx, reader, id, deps.ReportDiagnostic)
	if err = reader.Close(); err != nil {
		observationdiag.Report(deps.ReportDiagnostic, fmt.Errorf("delegate: task activity observation: %w", err))
	}
	return state
}

func controlRemote(ctx context.Context, request remoteprotocol.Request, response remoteprotocol.Response, deps Dependencies) remoteprotocol.Response {
	a := Arguments{Values: commandinput.Values{Command: string(request.Operation), Root: request.Root, TaskID: request.TaskID, After: request.After, Watch: time.Duration(request.WatchNanos)}}
	if request.Operation == remoteprotocol.Cancel {
		if request.Control == nil {
			response.Failure = remoteprotocol.FailureResponse("invalid_control", remoteprotocol.ErrProtocol)
			return response
		}
		a.remoteCancelID = request.Control.ID
	}
	if request.Operation == remoteprotocol.Reply || request.Operation == remoteprotocol.Steer {
		return remoteinteraction.Submit(ctx, request, response, func(ctx context.Context, root string, create bool) (*taskdir.Store, error) {
			return openStoreContext(ctx, root, deps.storeDependencies(), create)
		}, func(response remoteprotocol.Response, envelope controlresponse.Envelope, cause error) remoteprotocol.Response {
			return remoteTaskReply(ctx, response, envelope, cause, deps)
		})
	}
	result := runCommandContext(ctx, a, deps)
	return remoteTaskReply(ctx, response, result.response, result.err, deps)
}

func dispatchRemoteAdmission(ctx context.Context, request remoteprotocol.Request, binding *taskremote.RemoteBinding, deps Dependencies) commandResult {
	intent := request.Intent
	a := Arguments{Values: commandinput.Values{Command: "dispatch", Root: intent.Destination.Root, TaskID: intent.TaskID, Provider: intent.Provider, Cwd: intent.RemoteCwd, Config: intent.Config, BriefBytes: request.Data}, remoteBinding: binding}
	if request.Operation == remoteprotocol.Admit {
		deps = deps.withCapturedEnvironmentContext(ctx)
	}
	options := dispatchOptionsContext(ctx, deps, false)
	if request.ResourceGuards != nil {
		options.ResourceGuards = *request.ResourceGuards
	}
	var result commandResult
	if request.Operation == remoteprotocol.Reconcile {
		result = dispatchCommandResult(remoteadmit.ReconcileRemoteContext(ctx, dispatchRequest(a, deps), options))
	} else {
		result = dispatchCommandResult(remoteadmit.AdmitRemoteContext(ctx, dispatchRequest(a, deps), options))
	}
	return result
}

func (a remoteLocalAdapter) Retired(ctx context.Context, pin taskdir.RootPin, request remoteprotocol.Request, response remoteprotocol.Response, cause error) remoteprotocol.Response {
	return remotepassive.Retired(ctx, pin, request, response, cause, a.Read, a.deps.ReportDiagnostic)
}

func runRemoteCLI(a Arguments, deps Dependencies, stdout, stderr io.Writer) int {
	return remotecli.Run(a.Values, remoteFeature(deps.normalized()), deps.Input, stdout, stderr)
}
