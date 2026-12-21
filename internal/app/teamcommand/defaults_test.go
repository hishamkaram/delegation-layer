package teamcommand_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/teamcatalog"
	teamcli "github.com/hishamkaram/delegation-layer/internal/app/teamcommand/testsupport/cli"

	teamfixture "github.com/hishamkaram/delegation-layer/internal/app/teamcommand/testsupport"
)

func TestTeamsCLIDefaultUnsetResolvedStaleAndClear(t *testing.T) {
	deps, cwd, root := teamcli.Project(t)
	exit, response := teamcli.Default(t, teamCaller(deps), cwd, root, "show")
	teamcli.RequireDefault(t, exit, response, "unset")
	if _, err := os.Lstat(filepath.Dir(deps.Path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("default show initialized catalog: %v", err)
	}
	exit, response = teamcli.Run(t, teamCaller(deps), teamfixture.Definition, "register", "--scope", "user", "--definition", "-")
	teamcli.RequireMutation(t, exit, response, "register", 1)
	exit, response = teamcli.Default(t, teamCaller(deps), cwd, root, "set", "--team-scope", "user", "--team", "review")
	teamcli.RequireMutation(t, exit, response, "default_set", 0)
	exit, response = teamcli.Default(t, teamCaller(deps), cwd, root, "show")
	teamcli.RequireDefault(t, exit, response, "resolved")
	exit, response = teamcli.Run(t, teamCaller(deps), "", "delete", "--scope", "user", "--team", "review", "--expected-revision", "1")
	teamcli.RequireMutation(t, exit, response, "delete", 2)
	exit, response = teamcli.Default(t, teamCaller(deps), cwd, root, "show")
	teamcli.RequireDefault(t, exit, response, "stale")
	if response.Default.Reference == nil || len(response.Diagnostics) != 1 || response.Status != "partial" {
		t.Fatalf("stale: exit=%d response=%+v", exit, response)
	}
	exit, response = teamcli.Default(t, teamCaller(deps), cwd, root, "clear")
	teamcli.RequireMutation(t, exit, response, "default_clear", 0)
	exit, response = teamcli.Default(t, teamCaller(deps), cwd, root, "set", "--team-scope", "user", "--team", "missing")
	if exit != 2 || response.Failure == nil || response.Failure.Code != "not_found" {
		t.Fatalf("invalid default: exit=%d response=%+v", exit, response)
	}
	exit, response = teamcli.Default(t, teamCaller(deps), cwd, root, "show")
	teamcli.RequireDefault(t, exit, response, "unset")
}

func registerTeamsScopesForTest(t *testing.T) (teamcatalog.Source, string, string) {
	t.Helper()
	deps, cwd, root := teamcli.Project(t)
	if exit, response := teamcli.Run(t, teamCaller(deps), teamfixture.Definition, "register", "--scope", "user", "--definition", "-"); exit != 0 {
		t.Fatalf("register user: %+v", response)
	}
	definition := strings.Replace(teamfixture.Definition, `"name":"Review"`, `"name":"Project Review"`, 1)
	exit, response := teamcli.Run(t, teamCaller(deps), definition, "register", "--scope", "project", "--cwd", cwd, "--project-root", root, "--definition", "-")
	if exit != 0 {
		t.Fatalf("register project: exit=%d response=%+v", exit, response)
	}
	return deps, cwd, root
}

func TestTeamsCLIExplicitProjectListKeepsSameNameScopesSeparate(t *testing.T) {
	deps, cwd, root := registerTeamsScopesForTest(t)
	exit, response := teamcli.Run(t, teamCaller(deps), "", "list", "--cwd", cwd, "--project-root", root)
	requireTeamsPage(t, exit, response, []string{"review", "review"}, "")
	if (*response.Teams)[0].Reference.Scope != "project" || (*response.Teams)[1].Reference.Scope != "user" {
		t.Fatalf("mixed list: exit=%d response=%+v", exit, response)
	}
	exit, response = teamcli.Run(t, teamCaller(deps), "", "show", "--scope", "project", "--team", "review", "--cwd", cwd, "--project-root", root)
	if exit != 0 || response.Team == nil || response.Team.Definition.Name != "Project Review" {
		t.Fatalf("scoped show: exit=%d response=%+v", exit, response)
	}
	exit, response = teamcli.Run(t, teamCaller(deps), "", "list")
	requireTeamsPage(t, exit, response, []string{"review"}, "")
	if (*response.Teams)[0].Reference.Scope != "user" {
		t.Fatalf("implicit project context: exit=%d response=%+v", exit, response)
	}
}

func TestTeamsCLIUnavailableProjectKeepsUserTeams(t *testing.T) {
	deps, cwd, root := registerTeamsScopesForTest(t)
	deps.Environment = []string{"PATH=" + t.TempDir()}
	exit, response := teamcli.Run(t, teamCaller(deps), "", "list", "--cwd", cwd, "--project-root", root)
	if exit != 0 || response.Status != "partial" || response.Teams == nil || len(*response.Teams) != 1 || len(response.Diagnostics) != 1 {
		t.Fatalf("Git unavailable hid usable user Teams: exit=%d response=%+v", exit, response)
	}
	exit, response = teamcli.Default(t, teamCaller(deps), cwd, root, "show")
	if exit != 1 || response.Failure == nil {
		t.Fatalf("Git unavailable treated as non-Git: exit=%d response=%+v", exit, response)
	}
}
