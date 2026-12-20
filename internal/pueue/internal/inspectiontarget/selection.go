package inspectiontarget

import (
	"context"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/callbackedit"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Check(ctx context.Context, root string, target supervisorref.SupervisorRef, selectPair func(context.Context) (string, string, error), runner string) error {
	if selectPair == nil {
		return protocol.ErrConfiguration
	}
	clientPath, daemonPath, err := selectPair(ctx)
	if err != nil {
		return err
	}
	if clientPath != target.ClientExecutable || daemonPath != target.DaemonExecutable {
		return protocol.ErrBinding
	}
	if runner == "" {
		return nil
	}
	data, err := recordfile.Read(target.ConfigPath, protocol.MaxControlBytes)
	if err != nil {
		return err
	}
	_, changed, err := callbackedit.InstalledCallback(data, filepath.Join(root, privatepath.SupervisorDirectory), runner)
	if err != nil || changed {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return nil
}
