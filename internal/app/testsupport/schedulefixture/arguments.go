package schedulefixture

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"

	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
)

func CreateArgs(t *testing.T) commandinput.Values {
	t.Helper()
	parent := t.TempDir()
	cwd := filepath.Join(parent, "workspace")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	brief := filepath.Join(parent, "brief")
	if err := os.WriteFile(brief, []byte("requested brief"), 0o600); err != nil {
		t.Fatal(err)
	}
	return commandinput.Values{Config: taskrequest.TaskConfig{Budget: "1m"}, Root: filepath.Join(parent, "state"), Cwd: cwd, Brief: brief, Auto: true, ScheduleCron: "0 9 * * *"}
}

func CreateArgv(a commandinput.Values) []string {
	return []string{"--root", a.Root, "schedule", "create", "--brief", a.Brief, "--budget", a.Config.Budget, "--cwd", a.Cwd, "--auto", "--cron", a.ScheduleCron, "--timezone", "UTC", "--id", ID, "--json"}
}
