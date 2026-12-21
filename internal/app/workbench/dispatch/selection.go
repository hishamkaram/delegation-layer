package dispatch

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/teamcatalog"
	"github.com/hishamkaram/delegation-layer/internal/app/workbench/dispatch/location"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
	teamcontract "github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

func Select(ctx context.Context, a commandinput.Values, target *taskteam.TeamTarget, registry func() predicate.Registry, source func(context.Context) teamcatalog.Source) (*teamcontract.Selection, error) {
	if target == nil && a.ExpectedTeamSelection != nil {
		return nil, teamcontract.ErrTeamSelectionChanged
	}
	if a.Device != "" {
		return nil, nil
	}
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return nil, err
	}
	cwd, err := location.Resolve(ctx, a, root, registry)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, nil
	}
	member, err := source(ctx).Lookup(ctx, *target, root, cwd, a.ProjectRoot)
	if err != nil {
		return nil, err
	}
	intent := taskteam.TeamIntent{Provider: a.Provider, Auto: a.Auto, Config: a.Config}
	selected, err := teamcontract.Select(member, intent)
	if err != nil {
		return nil, err
	}
	return &selected, nil
}
