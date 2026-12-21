package teamproject

import (
	"context"
	"os"
	"os/exec"
	"slices"

	isolatedcmd "github.com/hishamkaram/delegation-layer/internal/execution/isolated"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/teams"
	workspacegit "github.com/hishamkaram/delegation-layer/internal/workspace/git"
)

func Resolve(ctx context.Context, cwd, projectRoot string, environment []string) (taskteam.TeamProject, error) {
	git := workspacegit.Git{Runner: runner{}, Environment: slices.Clone(environment)}
	return teams.ResolveProject(ctx, cwd, projectRoot, git)
}

type runner struct{}

func (runner) Run(ctx context.Context, command *exec.Cmd) error {
	ownerExecutable, err := os.Executable()
	if err != nil {
		return err
	}
	return isolatedcmd.Run(ctx, ownerExecutable, command)
}

func ForReference(ctx context.Context, ref taskteam.TeamReference, cwd, projectRoot string, environment []string) (taskteam.TeamProject, error) {
	if ref.Project != nil && ref.Project.Kind == "directory" && projectRoot == "" {
		projectRoot = ref.Project.Path
	}
	project, err := Resolve(ctx, cwd, projectRoot, environment)
	if err != nil {
		return taskteam.TeamProject{}, err
	}
	if ref.Project != nil && *ref.Project != project {
		return taskteam.TeamProject{}, teams.ErrProjectMismatch
	}
	return project, nil
}
