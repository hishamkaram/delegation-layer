package successorbind_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorbind"
	teamcontract "github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

func TestTeamOrdinaryResumeInheritsPersistedContextWithoutCatalog(t *testing.T) {
	fixture := teamfixture.New(t)
	teamfixture.Seal(t, fixture)
	options := teamfixture.Options(t, fixture)
	lookups := 0
	options.Members = func(context.Context, taskteam.TeamTarget, string, string, string) (teamcontract.ResolvedMember, error) {
		lookups++
		return teamcontract.ResolvedMember{}, errors.New("catalog deleted")
	}
	config := taskrequest.TaskConfig{Permission: "read-only", Model: "explicit-successor-model", Effort: "experimental", Budget: "30s"}
	successor, err := admissionrequest.BuildRequest(fixture.Store.RootID, strings.Repeat("c", 32), fixture.Request.Provider, fixture.Request.CanonicalCwd, config, fixture.Brief, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = successorbind.Prepare(context.Background(), fixture.Store, options, &successor, fixture.Request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if lookups != 0 || !reflect.DeepEqual(successor.Team, fixture.Request.Team) || successor.RequestedConfig.Model != "explicit-successor-model" || successor.RequestedConfig.Effort != "experimental" {
		t.Fatalf("ordinary resume lost context/overrides or read catalog: %+v, lookups=%d", successor, lookups)
	}
	wantPrior := &taskspec.PriorSession{Provider: "fixture:test", ConversationID: "recorded-conversation", PredecessorTaskID: fixture.Request.TaskID}
	if !reflect.DeepEqual(successor.PriorSession, wantPrior) {
		t.Fatalf("resume prior session = %+v, want %+v", successor.PriorSession, wantPrior)
	}
	successor.Team.Roles[0].Responsibility = "Changed successor role."
	if !reflect.DeepEqual(fixture.Request.Team.Roles, []taskteam.TeamRoleContext{{ID: "reviewer", Name: "Reviewer", Responsibility: "Check correctness."}}) {
		t.Fatal("ordinary resume shared predecessor Team context")
	}
}
