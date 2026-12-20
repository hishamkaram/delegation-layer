package teamfixture

import (
	"strings"
	"testing"

	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/storefixture"
)

type Fixture struct {
	Store   *taskdir.Store
	TaskDir *taskdir.TaskDir
	Request *taskspec.TaskRecord
	Meta    *taskmeta.MetaRecord
	Brief   []byte
}

func New(t *testing.T) Fixture {
	t.Helper()
	store := storefixture.NewStore(t)
	template, original := testsupport.NewAppTaskInStore(t, store, strings.Repeat("a", 32), false, nil)
	t.Cleanup(func() {
		if err := template.Close(); err != nil {
			t.Error(err)
		}
	})
	_, meta, err := template.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request := *original
	request.TaskID, meta.TaskID = strings.Repeat("b", 32), strings.Repeat("b", 32)
	request.RequestedConfig.Model, request.RequestedConfig.Effort = "member-model-v1", "member-effort-v1"
	meta.RequestedConfig = request.RequestedConfig
	meta.Environment, meta.EnvironmentRecorded = []string{}, true
	request.Team = &taskteam.TeamContext{
		SchemaVersion: 1, TeamRevision: 3, TeamName: "Review team", TeamPurpose: "Review changes.", MemberName: "Primary",
		Target: taskteam.TeamTarget{
			Team:     taskteam.TeamReference{Scope: "project", TeamID: "review-team", Project: &taskteam.TeamProject{Kind: "directory", Path: request.CanonicalCwd}},
			MemberID: "primary", CatalogID: "0123456789abcdef0123456789abcdef",
		},
		Roles:  []taskteam.TeamRoleContext{{ID: "reviewer", Name: "Reviewer", Responsibility: "Check correctness."}},
		Intent: taskteam.TeamIntent{Config: taskrequest.TaskConfig{Permission: "read-only"}},
	}
	brief := []byte("brief")
	td, err := store.CreateTask(request.TaskID, &request, brief, meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return Fixture{Store: store, TaskDir: td, Request: &request, Meta: meta, Brief: brief}
}

func (fixture Fixture) Replay() dispatchrequest.DispatchRequest {
	target := fixture.Request.Team.Target.Clone()
	intent := fixture.Request.Team.Intent
	return dispatchrequest.DispatchRequest{
		Root: fixture.Store.Root, TaskID: fixture.Request.TaskID, Cwd: fixture.Request.CanonicalCwd, BriefBytes: append([]byte(nil), fixture.Brief...),
		TeamTarget: &target, Provider: intent.Provider, Auto: intent.Auto, Config: intent.Config,
	}
}
