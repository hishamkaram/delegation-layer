package workercommand

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
)

func TestLifetimeWorkerArgumentsPreserveOperationKind(t *testing.T) {
	taskID := strings.Repeat("a", 32)
	root := "/state/root"
	ordinary := arguments(runnerargs.Values{Root: root, TaskID: taskID})
	if got, want := strings.Join(ordinary, " "), "--lifetime-child --lifetime-fd 3 --supervised --root "+root+" "+taskID; got != want {
		t.Fatalf("ordinary arguments = %q, want %q", got, want)
	}
	inspection := arguments(runnerargs.Values{Root: root, TaskID: taskID, Inspection: true})
	if got, want := strings.Join(inspection, " "), "--inspection --lifetime-child --lifetime-fd 3 --supervised --root "+root+" "+taskID; got != want {
		t.Fatalf("inspection arguments = %q, want %q", got, want)
	}
}

func TestLifetimeWorkerCommandUsesCanonicalRootAndExplicitDirectory(t *testing.T) {
	realRoot := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(realRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "state-link")
	if err := os.Symlink(realRoot, alias); err != nil {
		t.Fatal(err)
	}
	canonicalRoot, err := taskstatepath.ResolveRoot(alias)
	if err != nil {
		t.Fatal(err)
	}
	parsed := runnerargs.Values{Root: alias, TaskID: strings.Repeat("b", 32)}
	worker, err := Command("/usr/bin/true", canonicalRoot, parsed)
	if err != nil {
		t.Fatal(err)
	}
	if worker.Dir != canonicalRoot || !filepath.IsAbs(worker.Dir) {
		t.Fatalf("worker directory = %q, want canonical absolute root %q", worker.Dir, canonicalRoot)
	}
	arguments := strings.Join(worker.Args[1:], " ")
	if !strings.Contains(arguments, "--root "+canonicalRoot+" ") || strings.Contains(arguments, alias) {
		t.Fatalf("worker arguments did not replace symlink root: %q", arguments)
	}
}
