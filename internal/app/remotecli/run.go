package remotecli

import (
	"context"
	"encoding/json"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/interactioninput"
	"github.com/hishamkaram/delegation-layer/internal/app/nativeview"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/dispatch"
	"github.com/hishamkaram/delegation-layer/internal/app/remoteexit"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
)

func Run(a commandinput.Values, client remotecommands.Client, input io.Reader, stdout, stderr io.Writer) int {
	if a.Command == "remote" && a.RemoteAction == "serve" {
		return client.Serve(input, stdout)
	}
	ctx, cancel := context.WithTimeout(context.Background(), remote.DefaultTransferTimeout)
	defer cancel()
	report, err := Origin(ctx, a, client)
	if err != nil {
		report.Error = err.Error()
		report.ControlFact, report.Failure = controlresponse.FactOf(err), nativeview.UnusableInput(err)
	}
	report.SchemaVersion, report.Command = commandoutput.SchemaVersion, a.Command
	if encodeErr := json.NewEncoder(stdout).Encode(report); encodeErr != nil {
		return commandoutput.CLIError(stderr, encodeErr, 1)
	}
	return remoteexit.Code(a.Command, report, err)
}

func Origin(ctx context.Context, a commandinput.Values, client remotecommands.Client) (remotecommands.Report, error) {
	switch {
	case a.Command == "remote" && (a.RemoteAction == "usage" || a.RemoteAction == "retire"):
		return client.Storage(ctx, a.Root, remotecommands.StorageInput{Action: a.RemoteAction, TaskID: a.TaskID, Scope: a.RemoteScope, Apply: a.RemoteApply})
	case a.Command == "remote" && a.RemoteAction == "list":
		return client.List(ctx, a.Root, a.RemoteAfter)
	case a.Command == "devices":
		return client.Device(ctx, a.Root, remotecommands.DeviceInput{Action: a.RemoteAction, Device: a.Device, SSHConfig: a.SSHConfig, Fingerprint: a.Fingerprint, RemoteExecutable: a.RemoteExecutable, RemoteRoot: a.RemoteRoot, Provider: a.Provider, RemoteCwd: a.RemoteCwd})
	case a.Command == "dispatch":
		return client.Dispatch(ctx, a.Root, dispatch.Input{TaskID: a.TaskID, Device: a.Device, SSHConfig: a.SSHConfig, RemoteExecutable: a.RemoteExecutable, RemoteRoot: a.RemoteRoot, RemoteCwd: a.RemoteCwd, Provider: a.Provider, Brief: a.Brief, BriefBytes: a.BriefBytes, InputManifest: a.InputManifest, OutputManifest: a.OutputManifest, Config: a.Config, InteractionOmitted: a.InteractionOmitted, ResourceGuards: a.ResourceGuards})
	default:
		var message *taskinteraction.InteractionMessage
		var messageError error
		if a.Command == "reply" || a.Command == "steer" {
			value, err := interactioninput.Read(a, author.CLI)
			messageError = err
			message = &value
		}
		return client.Task(ctx, a.Root, remotecommands.TaskInput{Logs: remotecommands.LogInput{Stream: a.LogStream, Cursor: a.LogCursor, Offset: a.LogOffset, Limit: a.LogLimit, OffsetSet: a.LogOffsetSet}, Operation: a.Command, TaskID: a.TaskID, OutputDirectory: a.OutputDirectory, Watch: a.Watch, After: a.After, Control: message, ControlError: messageError})
	}
}
