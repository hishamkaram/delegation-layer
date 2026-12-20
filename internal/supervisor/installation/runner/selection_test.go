package runner

import (
	"os"
	"path/filepath"
	"testing"

	installlayout "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/internal/layout"
	fixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
)

func TestManagedRunnerResolvesFromSymlinkedHomebrewExecutable(t *testing.T) {
	root := t.TempDir()
	cellarBin := filepath.Join(root, "Cellar", "delegation-layer", "1.0", "bin")
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(cellarBin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	delegate := filepath.Join(cellarBin, "delegate")
	runner := filepath.Join(cellarBin, "delegate-run")
	fixtureexecutable.WriteExecutable(t, delegate, "delegate")
	fixtureexecutable.WriteExecutable(t, runner, "delegate-run")
	linkedDelegate := filepath.Join(bin, "delegate")
	if err := os.Symlink(delegate, linkedDelegate); err != nil {
		t.Fatal(err)
	}

	got := installlayout.ManagedRunnerFromExecutable(linkedDelegate)
	want, err := filepath.EvalSymlinks(runner)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("managed runner = %q, want canonical sibling %q", got, want)
	}

	linkedRunner := filepath.Join(bin, "delegate-run")
	if linkErr := os.Symlink(runner, linkedRunner); linkErr != nil {
		t.Fatal(linkErr)
	}
	selected, err := ResolveRunner(linkedRunner, "")
	if err != nil || selected != want {
		t.Fatalf("explicit installed alias = %q, want canonical runner %q: %v", selected, want, err)
	}
}
