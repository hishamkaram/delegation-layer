package replay

import (
	"context"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/dispatch"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/internal/selection"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	peercheck "github.com/hishamkaram/delegation-layer/internal/remote/capability"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskbriefinput "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/briefinput"
)

func Validate(ctx context.Context, a dispatch.Input, intent remoteprotocol.Intent) error {
	config, configErr := peercheck.NormalizeOutputSilenceConfig(a.Config)
	if configErr != nil {
		return configErr
	}
	a.Config = config
	a.Config.Interactive = interactionmode.Settle(a.Config.Interactive, a.InteractionOmitted, intent.Config.Interactive)

	brief, err := taskbriefinput.ReadBriefInput(a.Brief, a.BriefBytes)
	if err != nil {
		return err
	}
	if a.Device != intent.Device || a.Provider != intent.Provider || taskdigest.ComputeSHA256(brief) != intent.Brief.SHA256 || !sameRemoteConfig(a.Config, intent.Config) || a.RemoteExecutable != intent.Executable || a.SSHConfig != intent.SSHConfig {
		return remoteprotocol.ErrConflict
	}
	if a.RemoteRoot != "" && a.RemoteRoot != intent.Destination.Root {
		return remoteprotocol.ErrConflict
	}
	outputs, err := selection.Outputs(a.OutputManifest)
	if err != nil {
		return err
	}
	if !slices.Equal(outputs, intent.OutputPaths) {
		return remoteprotocol.ErrConflict
	}
	return validateRemoteReplayInputs(ctx, a, intent)
}

func validateRemoteReplayInputs(ctx context.Context, a dispatch.Input, intent remoteprotocol.Intent) error {
	if a.InputManifest == "" {
		if intent.InputSHA256 != "" || a.RemoteCwd != intent.RemoteCwd {
			return remoteprotocol.ErrConflict
		}
		return nil
	}
	source, paths, err := selection.Inputs(a.InputManifest)
	if err != nil {
		return err
	}
	digest, err := selection.Digest(source, paths)
	if err != nil {
		return err
	}
	if digest != intent.InputSelectionSHA256 {
		return remoteprotocol.ErrConflict
	}

	return nil
}

func sameRemoteConfig(a, b taskrequest.TaskConfig) bool {
	left, err := controlrecord.MarshalCanonical(a)
	if err != nil {
		return false
	}
	right, err := controlrecord.MarshalCanonical(b)
	return err == nil && string(left) == string(right)
}
