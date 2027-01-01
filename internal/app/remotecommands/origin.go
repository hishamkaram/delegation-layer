package remotecommands

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/internal/cacheview"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/internal/originintent"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/internal/peer"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/internal/upload"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/probe"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/watch"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/cancelintent"
	connretry "github.com/hishamkaram/delegation-layer/internal/remote/connection"
	obscache "github.com/hishamkaram/delegation-layer/internal/remote/observation"
	remotecollect "github.com/hishamkaram/delegation-layer/internal/remote/payload/collect"
	remoteretirement "github.com/hishamkaram/delegation-layer/internal/remote/payload/retirement"
	remoteusage "github.com/hishamkaram/delegation-layer/internal/remote/payload/usage"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/sshconfig"
	"github.com/hishamkaram/delegation-layer/internal/sshtransport"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/targetabsence"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
)

type Report struct {
	Stages        []probe.Stage                                `json:"stages,omitempty"`
	Usage         map[string]remoteusage.UsageReport           `json:"usage,omitempty"`
	Retirement    map[string]remoteretirement.RetirementReport `json:"retirement,omitempty"`
	Logs          *remoteprotocol.LogReport                    `json:"logs,omitempty"`
	References    []string                                     `json:"references,omitempty"`
	NextCursor    string                                       `json:"next_cursor,omitempty"`
	SchemaVersion int                                          `json:"schema_version"`
	Command       string                                       `json:"command"`
	TaskID        string                                       `json:"task_id,omitempty"`
	Connectivity  string                                       `json:"connectivity"`
	ObservedAt    string                                       `json:"observed_at,omitempty"`
	Remote        *remoteprotocol.Response                     `json:"remote,omitempty"`
	Downloads     []remotecollect.DownloadReport               `json:"downloads,omitempty"`
	Cached        *obscache.Record                             `json:"last_observation,omitempty"`
	Devices       []string                                     `json:"devices,omitempty"`
	Diagnostics   []string                                     `json:"diagnostics,omitempty"`
	ControlFact   *controlresponse.ControlFact                 `json:"control_fact,omitempty"`
	Failure       *failureview.Failure                         `json:"failure,omitempty"`
	Error         string                                       `json:"error,omitempty"`
}

func remoteCLI(ctx context.Context, a originRequest, c Client) (Report, error) {
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return Report{}, err
	}
	if a.Command == "remote" && a.RemoteAction == "list" {
		return listRemoteReferences(ctx, root, a.RemoteAfter, c)
	}
	if a.Command == "devices" {
		configuration, loadErr := peer.Load(a.SSHConfig)
		if loadErr != nil {
			return Report{}, loadErr
		}
		return remoteDeviceCLI(ctx, a, c, root, configuration)
	}
	return remoteTaskCLI(ctx, a, c, root)
}

func remoteDeviceCLI(ctx context.Context, a originRequest, c Client, root string, configuration *sshconfig.Config) (report Report, resultErr error) {
	report.Connectivity = "not_connected"
	if a.RemoteAction == "list" {
		report.Devices = configuration.Aliases()
		return report, nil
	}
	connection, err := configuration.Resolve(a.Device)
	if err != nil {
		return report, err
	}
	options := sshtransport.Options{KnownHostsFile: filepath.Join(root, "remote-known_hosts"), DelegateExecutable: a.RemoteExecutable, Environment: c.environment}
	if a.RemoteAction == "trust" {
		return report, enrollRemoteDevice(ctx, connection, options, a.Fingerprint, c, root)
	}
	response, err := peer.New(connection, options).Call(ctx, remoteprotocol.Request{Version: remoteprotocol.ProtocolVersion, Operation: remoteprotocol.Hello, Root: a.RemoteRoot, Provider: a.Provider, Cwd: a.RemoteCwd})
	report.Remote = &response
	if err == nil {
		report.Connectivity = "connected"
	}
	return report, err
}

func remoteTaskCLI(ctx context.Context, a originRequest, c Client, root string) (report Report, resultErr error) {
	report.Connectivity = "not_connected"
	create := a.Command == "dispatch"
	store, err := c.Stores.Open(ctx, root, create, c.pin)
	if err != nil {
		return report, err
	}
	defer func() {
		if !taskdir.CleanupRetainsStore(resultErr, store) {
			resultErr = errors.Join(resultErr, store.Close())
		}
	}()
	id, err := remoteCLIIdentifier(a)
	if err != nil {
		return report, err
	}
	report.TaskID = remoteprotocol.Handle(id)
	reference, err := remote.OpenReference(ctx, store, id, create)
	if err != nil {
		return report, targetabsence.RemoteTask(store, id, err)
	}
	defer func() { resultErr = errors.Join(resultErr, reference.Close()) }()
	intent, err := originintent.Resolve(ctx, originintent.Request{Input: a.Input, Command: a.Command, OutputDirectory: a.OutputDirectory}, store, id, reference, c.environment)
	if err != nil {
		return report, err
	}
	coordinator, err := c.prepareRemoteTaskCoordinator(ctx, a, root, intent, reference)
	if err != nil {
		return report, err
	}
	a, err = prepareRemoteCall(ctx, a, store, intent, coordinator)
	if err != nil {
		return report, err
	}
	report.Cached, report.Diagnostics = cacheview.Refresh(ctx, reference, report.Cached, report.Diagnostics)
	response, err := c.runRemoteTaskOperation(ctx, a, coordinator, reference)
	report.Remote = &response
	var operationErr *connretry.OperationError
	if err == nil || errors.As(err, &operationErr) {
		report.Connectivity = "connected"
		report.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if ctx.Err() == nil {
		report.Cached, report.Diagnostics = cacheview.Refresh(ctx, reference, report.Cached, report.Diagnostics)
	}
	if err == nil && a.Command == "collect" && a.OutputDirectory != "" {
		report.Downloads, err = remotecollect.CollectFiles(ctx, store, coordinator, intent, a.OutputDirectory)
	}
	return report, err
}

func remoteCLIIdentifier(a originRequest) (string, error) {
	if a.Command != "dispatch" {
		return remoteprotocol.ParseHandle(a.TaskID)
	}
	if a.TaskID == "" {
		return randomid.NewTaskID()
	}
	return a.TaskID, recordid.ValidateTaskID(a.TaskID)
}

func (c Client) runRemoteTaskOperation(ctx context.Context, a originRequest, coordinator remote.Coordinator, reference *remote.Reference) (remoteprotocol.Response, error) {
	switch a.Command {
	case "dispatch":
		return coordinator.Dispatch(ctx, reference)
	case "remote":
		return coordinator.Reconcile(ctx, reference)
	case "status", "collect", "events":
		return watch.Observe(ctx, watch.Request{Command: a.Command, Watch: a.Watch, After: a.After}, c.Envelopes, coordinator, reference)
	case "cancel":
		return coordinator.Control(ctx, reference, remoteprotocol.Cancel, remoteprotocol.Control{ID: a.remoteCancelID})
	case "reply", "steer":
		message, err := a.message()
		if err != nil {
			return remoteprotocol.Response{}, err
		}
		return coordinator.Control(ctx, reference, remoteprotocol.Operation(a.Command), remoteprotocol.Control{ID: message.ID, Message: &message})
	default:
		return remoteprotocol.Response{}, fmt.Errorf("%s is unsupported for remote references", a.Command)
	}
}

func prepareRemoteCall(ctx context.Context, a originRequest, store *taskdir.Store, intent remoteprotocol.Intent, coordinator remote.Coordinator) (originRequest, error) {
	if a.Command == "dispatch" {
		if err := upload.Pending(ctx, store, intent, coordinator); err != nil {
			return a, err
		}
	}
	if a.Command == "cancel" {
		var err error
		a.remoteCancelID, err = cancelintent.RequestID(ctx, store, intent.TaskID)
		if err != nil {
			return a, err
		}
	}
	return a, nil
}

// prepareRemoteTaskCoordinator validates override support before any snapshot
// upload. The returned coordinator owns the invocation-local verified result.
func (c Client) prepareRemoteTaskCoordinator(ctx context.Context, a originRequest, root string, intent remoteprotocol.Intent, reference *remote.Reference) (remote.Coordinator, error) {
	coordinator, err := peer.Recorded(root, intent, c.environment)
	if err != nil {
		return remote.Coordinator{}, err
	}
	if a.Command == "dispatch" {
		coordinator.ResourceGuards = a.ResourceGuards
		coordinator, err = coordinator.PrepareDispatch(ctx, reference)
		if err != nil {
			return remote.Coordinator{}, err
		}
	}
	return coordinator, nil
}
