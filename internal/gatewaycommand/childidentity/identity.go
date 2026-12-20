package childidentity

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/guisource"
	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/currentexec"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/sourceconflict"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/envsnapshot"
)

type Invocation struct {
	Root, Profile string
	Accepted      bool
	Dependencies  gatewayoptions.Dependencies
}

func (c Invocation) Validate(ctx context.Context, request guiupgrade.Request) error {
	if err := c.Identity(request); err != nil {
		return err
	}
	local, err := c.Dependencies.Client.ProfileMigrationSource(ctx, c.Profile)
	if err != nil {
		return prooferr.Classify(task.ErrRequestConflict, err)
	}
	if guisource.FromLocal(local) != request.SavedSource {
		return sourceconflict.NewSourceConflict(sourceconflict.ConflictChildSource, sourceconflict.ConflictSavedSourceChanged)
	}
	return guisource.Guard(ctx, c.Dependencies.Predicates, request.Root, request.ExpectedRoot)
}

func (c Invocation) Identity(request guiupgrade.Request) error {
	if request.Root != c.Root || request.Profile != c.Profile {
		return sourceconflict.NewSourceConflict(sourceconflict.ConflictChildIdentity, sourceconflict.ConflictScopeChanged)
	}
	if request.Accepted != c.Accepted {
		return sourceconflict.NewSourceConflict(sourceconflict.ConflictChildIdentity, sourceconflict.ConflictAcceptanceChanged)
	}
	if envsnapshot.Value(c.Dependencies.Environment, "PATH") != request.RuntimePATH {
		return sourceconflict.NewSourceConflict(sourceconflict.ConflictChildIdentity, sourceconflict.ConflictRuntimePATHChanged)
	}
	executable, err := currentexec.Resolve(c.Dependencies.Executable)
	if err != nil || executable != request.Executable {
		return prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	if request.ExpectedOperation != "" {
		if _, err = upgradestate.ParseUpgradeOperationID(request.ExpectedOperation); err != nil {
			return err
		}
	}
	return nil
}
