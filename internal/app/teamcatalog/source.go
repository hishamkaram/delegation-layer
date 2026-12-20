package teamcatalog

import (
	"context"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	"github.com/hishamkaram/delegation-layer/internal/app/teamcatalog/location"
	"github.com/hishamkaram/delegation-layer/internal/app/teamdefaults"
	"github.com/hishamkaram/delegation-layer/internal/app/teamfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/teamproject"
	"github.com/hishamkaram/delegation-layer/internal/config"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/teams"
	"github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

// Source binds Team operations to a single captured command environment.
type Source struct {
	Path        string
	Environment []string
	Providers   commonprovider.Catalog
}

func (s Source) Open() (*teams.Catalog, error) {
	path, err := location.Resolve(s.Path, s.Environment)
	if err != nil {
		return nil, err
	}
	return teams.New(path, func(defaults contract.ExecutionDefaults) error {
		catalog := s.Providers
		if catalog.IsZero() {
			catalog = nativecatalog.New()
		}
		if err := teamdefaults.Validate(catalog, defaults); err != nil {
			return teamfailure.InvalidInput(err)
		}
		return nil
	}), nil
}

func (s Source) Lookup(ctx context.Context, target taskteam.TeamTarget, root, cwd, projectRoot string) (contract.ResolvedMember, error) {
	path, err := location.Resolve(s.Path, s.Environment)
	if err != nil {
		return contract.ResolvedMember{}, err
	}
	canonicalRoot, err := config.CanonicalizePath(root)
	if err != nil {
		return contract.ResolvedMember{}, err
	}
	if config.PathsOverlap(canonicalRoot, path) {
		return contract.ResolvedMember{}, fmt.Errorf("%w: execution root and Team catalog must not overlap", taskteam.ErrInvalidTeamSelection)
	}
	s.Path = path
	target = target.Clone()
	if target.Team.Scope == "project" {
		project, projectErr := teamproject.ForReference(ctx, target.Team, cwd, projectRoot, s.Environment)
		if projectErr != nil {
			return contract.ResolvedMember{}, projectErr
		}
		target.Team.Project = &project
	}
	if err = taskteam.ValidateTeamTarget(target, false); err != nil {
		return contract.ResolvedMember{}, teamfailure.InvalidInput(err)
	}
	catalog, err := s.Open()
	if err != nil {
		return contract.ResolvedMember{}, err
	}
	return catalog.ResolveMember(ctx, target)
}
