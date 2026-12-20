// Package remotecommands owns remote command workflows over existing protocol,
// transport, task-store and local-command authorities.
package remotecommands

import (
	"context"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/dispatch"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/probe"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/retiredadmission"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/watch"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// LocalCommands retains canonical lifecycle execution and full public envelope
// encoding in the frontend. Each operation receives the selected root pin.
type LocalCommands interface {
	Probe(context.Context, taskdir.RootPin, remoteprotocol.Request, remoteprotocol.Response) remoteprotocol.Response
	Admit(context.Context, taskdir.RootPin, remoteprotocol.Request, *taskremote.RemoteBinding, remoteprotocol.Response) remoteprotocol.Response
	retiredadmission.Projection
	Observe(context.Context, taskdir.RootPin, remoteprotocol.Request, remoteprotocol.Response, bool) remoteprotocol.Response
}

type Client struct {
	environment []string
	Stores      retiredadmission.Stores
	Local       LocalCommands
	Envelopes   watch.EnvelopeInspector
	pin         *taskdir.RootPin
}

type TaskInput struct {
	Logs            LogInput
	Operation       string
	TaskID          string
	OutputDirectory string
	Watch           time.Duration
	After           uint64
	Control         *taskinteraction.InteractionMessage
	// ControlError preserves a frontend parsing failure until control submission.
	ControlError error
}
type DeviceInput struct {
	Action           string
	Device           string
	SSHConfig        string
	Fingerprint      string
	RemoteExecutable string
	RemoteRoot       string
	Provider         string
	RemoteCwd        string
}

// originRequest is the workflow's invocation-local selection. It contains only
// remote command inputs and is never stored as task intent.
type originRequest struct {
	dispatch.Input
	Root            string
	Command         string
	RemoteAction    string
	RemoteAfter     string
	Fingerprint     string
	OutputDirectory string
	Watch           time.Duration
	After           uint64
	control         *taskinteraction.InteractionMessage
	controlError    error
	remoteCancelID  string
}

func (a originRequest) message() (taskinteraction.InteractionMessage, error) {
	if a.controlError != nil {
		return taskinteraction.InteractionMessage{}, a.controlError
	}
	if a.control == nil {
		return taskinteraction.InteractionMessage{}, remoteprotocol.ErrProtocol
	}
	return *a.control, nil
}

func (c Client) Dispatch(ctx context.Context, root string, a dispatch.Input) (Report, error) {
	c = c.captureEnvironment()
	return remoteCLI(ctx, originRequest{Root: root, Command: "dispatch", Input: a}, c)
}

func (c Client) Task(ctx context.Context, root string, a TaskInput) (Report, error) {
	c = c.captureEnvironment()
	if a.Operation == "logs" {
		return c.remoteLogs(ctx, root, a.TaskID, a.Logs)
	}
	return remoteCLI(ctx, originRequest{Root: root, Command: a.Operation, Input: dispatch.Input{TaskID: a.TaskID}, OutputDirectory: a.OutputDirectory, Watch: a.Watch, After: a.After, control: a.Control, controlError: a.ControlError}, c)
}

func (c Client) Device(ctx context.Context, root string, a DeviceInput) (Report, error) {
	c = c.captureEnvironment()
	report, err := remoteCLI(ctx, originRequest{Root: root, Command: "devices", RemoteAction: a.Action, Fingerprint: a.Fingerprint, Input: dispatch.Input{Device: a.Device, SSHConfig: a.SSHConfig, RemoteExecutable: a.RemoteExecutable, RemoteRoot: a.RemoteRoot, RemoteCwd: a.RemoteCwd, Provider: a.Provider}}, c)
	if a.Action == "probe" {
		report.Stages = probe.Stages(report.Remote, err, a.Provider, a.RemoteCwd)
	}
	return report, err
}

func (c Client) List(ctx context.Context, root, after string) (Report, error) {
	return remoteCLI(ctx, originRequest{Root: root, Command: "remote", RemoteAction: "list", RemoteAfter: after}, c)
}

func (c Client) captureEnvironment() Client {
	if c.environment == nil {
		c.environment = append([]string{}, os.Environ()...)
	}
	return c
}
