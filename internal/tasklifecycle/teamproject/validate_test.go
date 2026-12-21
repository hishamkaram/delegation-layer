package teamproject_test

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/teamproject"
)

func TestTeamPreparedProjectCheckUsesProvisionedCwd(t *testing.T) {
	fixture := teamfixture.New(t)
	request := fixture.Replay()
	request.TeamContext = fixture.Request.Team.Clone()
	preparedCwd := filepath.Join(t.TempDir(), "checkout")
	request.ProjectRoot = fixture.Request.CanonicalCwd
	checks := 0
	refusal := errors.New("project drift")
	options := dispatchscope.DispatchOptions{CheckTeamProject: func(_ context.Context, reference taskteam.TeamReference, cwd, projectRoot string) error {
		checks++
		if !reflect.DeepEqual(reference, fixture.Request.Team.Target.Team) || cwd != preparedCwd || projectRoot != request.ProjectRoot {
			t.Error("project check did not receive saved scope and prepared workspace")
		}
		return refusal
	}}
	if err := teamproject.Validate(context.Background(), request, options, preparedCwd); !errors.Is(err, refusal) || checks != 1 {
		t.Fatalf("prepared project check = %v, calls=%d", err, checks)
	}
	if err := teamproject.Validate(context.Background(), request, dispatchscope.DispatchOptions{}, preparedCwd); !errors.Is(err, taskteam.ErrInvalidTeamSelection) {
		t.Fatalf("project target without checker error = %v", err)
	}
	request.TeamTarget = nil
	if err := teamproject.Validate(context.Background(), request, options, preparedCwd); err != nil || checks != 1 {
		t.Fatalf("persisted replay reprobed project: %v, calls=%d", err, checks)
	}
}
