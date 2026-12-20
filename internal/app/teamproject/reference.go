package teamproject

import (
	"context"

	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
)

func Check(ctx context.Context, ref taskteam.TeamReference, cwd, projectRoot string, environment func() []string) error {
	if err := taskteam.ValidateTeamReference(ref); err != nil {
		return err
	}
	if ref.Scope == "user" {
		return nil
	}
	_, err := ForReference(ctx, ref, cwd, projectRoot, environment())
	return err
}
