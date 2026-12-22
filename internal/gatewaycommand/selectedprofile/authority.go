package selectedprofile

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/sdk"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/predicate"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/rootcontext"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

// Profile binds SDK state to the Native predicate catalog for this invocation.
type Profile struct {
	Client           sdk.Client
	Directory        string
	Predicates       predicate.Registry
	RegisterProfile  func(context.Context, string, string) error
	HandoffOperation string
}

func CheckStart(root string) error {
	pending, err := activation.Pending(root)
	if err != nil {
		return err
	}
	if pending {
		return activation.ErrConflict
	}
	return nil
}

func (c Profile) Inspect(ctx context.Context) (deviceclient.LocalContextInfo, error) {
	local, err := c.Client.LocalContext(ctx, c.Directory)
	if err != nil {
		return local, err
	}
	if selected, sourceErr := verifiedexec.LocatePath(local.DelegateExecutable); sourceErr != nil || selected != local.DelegateExecutable {
		return local, errors.Join(nativeupgrade.ErrInstallationMigrationRequired, sourceErr)
	}
	root, observation, err := rootcontext.Inspect(ctx, local.DelegateRoot, c.Predicates, false)
	if err != nil {
		return local, err
	}
	if root != local.DelegateRoot || observation.RootToken != local.DelegateRootContext {
		return local, taskfault.ErrIdentityMismatch
	}
	return local, nil
}
