package dispatch

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/internal/peer"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/internal/selection"
	peercheck "github.com/hishamkaram/delegation-layer/internal/remote/capability"
	remotesnapshot "github.com/hishamkaram/delegation-layer/internal/remote/payload/snapshot"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/sshconfig"
	"github.com/hishamkaram/delegation-layer/internal/sshtransport"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	taskbriefinput "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/briefinput"
)

type Input struct {
	BriefBytes       []byte
	TaskID           string
	Device           string
	SSHConfig        string
	RemoteExecutable string
	RemoteRoot       string
	RemoteCwd        string
	Provider         string
	Brief            string
	InputManifest    string
	OutputManifest   string
	Config           taskrequest.TaskConfig
	// InteractionOmitted means the caller chose no interaction mode. A first
	// dispatch is then ordinary and a repeat keeps the saved intent's mode. It
	// is never saved or sent.
	InteractionOmitted bool
	ResourceGuards     resourceadmission.GuardPolicy
}

func Prepare(ctx context.Context, a Input, store *taskdir.Store, id string, configuration *sshconfig.Config, environment []string) (remoteprotocol.Intent, []byte, error) {
	connection, err := configuration.Resolve(a.Device)
	if err != nil {
		return remoteprotocol.Intent{}, nil, err
	}
	brief, err := taskbriefinput.ReadBriefInput(a.Brief, a.BriefBytes)
	if err != nil {
		return remoteprotocol.Intent{}, nil, err
	}
	coordinator := peer.New(connection, sshtransport.Options{KnownHostsFile: filepath.Join(store.Root, "remote-known_hosts"), DelegateExecutable: a.RemoteExecutable, Environment: environment})
	response, err := coordinator.Call(ctx, remoteprotocol.Request{Version: remoteprotocol.ProtocolVersion, Operation: remoteprotocol.Prepare, Root: a.RemoteRoot})
	if err != nil {
		return remoteprotocol.Intent{}, nil, err
	}
	a.Config, err = peercheck.PrepareOutputSilenceConfig(a.Config, response.Capabilities)
	if err != nil {
		return remoteprotocol.Intent{}, nil, err
	}
	if err = peercheck.PrepareExecutionBudgetConfig(a.Config, response.Capabilities); err != nil {
		return remoteprotocol.Intent{}, nil, err
	}

	outputs, err := selection.Outputs(a.OutputManifest)
	if err != nil {
		return remoteprotocol.Intent{}, nil, err
	}
	intent := remoteprotocol.Intent{SSHConfig: a.SSHConfig, Version: remoteprotocol.ProtocolVersion, OriginRootID: store.RootID, TaskID: id, Device: a.Device, Executable: a.RemoteExecutable, Destination: response.Identity, Provider: a.Provider, Config: a.Config, RemoteCwd: a.RemoteCwd, Brief: remoteprotocol.Descriptor{Name: "brief", Length: int64(len(brief)), SHA256: taskdigest.ComputeSHA256(brief)}, OutputPaths: outputs}
	if slices.Contains(response.Capabilities, remoteprotocol.DataLayoutCapability) {
		intent.StorageLayout = taskremote.RemoteDataOrganized
	}
	if a.InputManifest != "" {
		source, paths, readErr := selection.Inputs(a.InputManifest)
		if readErr != nil {
			return intent, nil, readErr
		}
		intent.InputSelectionSHA256, err = selection.Digest(source, paths)
		if err != nil {
			return intent, nil, err
		}
		manifest, frozen, freezeErr := remotesnapshot.PrepareSnapshot(ctx, store, id, source, paths)
		if freezeErr != nil {
			return intent, nil, freezeErr
		}
		if closeErr := frozen.Close(); closeErr != nil {
			return intent, nil, closeErr
		}
		intent.InputSHA256, err = filemanifest.ManifestSHA256(manifest)
		if err != nil {
			return intent, nil, err
		}
		intent.RemoteCwd, err = remotedata.InputWorkspace(intent.StorageLayout, intent.Destination.Root, intent.Destination.RootID, id)
		if err != nil {
			return intent, nil, err
		}
	}
	return intent, brief, intent.Validate()
}
