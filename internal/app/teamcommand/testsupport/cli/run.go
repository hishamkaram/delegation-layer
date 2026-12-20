package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/teamcatalog"
	"github.com/hishamkaram/delegation-layer/internal/app/teamcommand"
	"github.com/hishamkaram/delegation-layer/internal/config"
)

type Invoke func([]string, io.Reader, io.Writer, io.Writer) int

func Source(t *testing.T) teamcatalog.Source {
	t.Helper()
	return teamcatalog.Source{Path: filepath.Join(t.TempDir(), "catalog", "teams.sqlite"), Environment: []string{}}
}

func Run(t *testing.T, invoke Invoke, definition string, argv ...string) (int, teamcommand.Response) {
	t.Helper()

	var stdout, stderr bytes.Buffer
	args := append([]string{"teams"}, argv...)
	args = append(args, "--json")
	exit := invoke(args, strings.NewReader(definition), &stdout, &stderr)
	var response teamcommand.Response
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("invalid response: exit=%d stdout=%s stderr=%s: %v", exit, stdout.String(), stderr.String(), err)
	}
	return exit, response
}

func RequireRevision(t *testing.T, invoke Invoke, revision int64, name string) {
	t.Helper()
	exit, response := Run(t, invoke, "", "show", "--scope", "user", "--team", "review")
	if exit != 0 || response.Team == nil || response.Team.Revision != revision || response.Team.Definition.Name != name {
		t.Fatalf("wrong durable state: exit=%d response=%+v", exit, response)
	}
}

func RequireMutation(t *testing.T, exit int, response teamcommand.Response, operation string, revision int64) {
	t.Helper()
	if exit != 0 || response.Mutation == nil || response.Mutation.Operation != operation || response.Mutation.Revision != revision {
		t.Fatalf("%s: exit=%d response=%+v", operation, exit, response)
	}
}

func Project(t *testing.T) (teamcatalog.Source, string, string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal("native Git is required for project resolution:", err)
	}
	root, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cwd := filepath.Join(root, "nested")
	if err = os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	deps := Source(t)
	deps.Environment = []string{"PATH=" + filepath.Dir(git), "HOME=" + t.TempDir(), "GIT_CEILING_DIRECTORIES=" + filepath.Dir(root), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
	return deps, cwd, root
}

func Default(t *testing.T, invoke Invoke, cwd, root, action string, flags ...string) (int, teamcommand.Response) {
	t.Helper()
	argv := []string{"default", action, "--cwd", cwd, "--project-root", root}
	return Run(t, invoke, "", append(argv, flags...)...)
}

func RequireDefault(t *testing.T, exit int, response teamcommand.Response, state string) {
	t.Helper()
	if exit != 0 || response.Default == nil || response.Default.State != state || response.Teams != nil {
		t.Fatalf("default %s: exit=%d response=%+v", state, exit, response)
	}
	if state == "resolved" && (response.Default.Team == nil || response.Default.Team.Revision != 1) {
		t.Fatalf("default lost resolved Team: %+v", response.Default)
	}
}
