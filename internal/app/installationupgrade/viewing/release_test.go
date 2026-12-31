package viewing

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/entry"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
)

func TestMain(m *testing.M) { os.Exit(goroutinecheck.Run(m)) }

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }

const root = "/state"

// installed selects a release of one version and returns its executable.
func installed(t *testing.T, version string) (activation.Installation, string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	release := filepath.Join(home, "releases", version+"-chosen")
	if err = os.MkdirAll(release, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(release, "delegate"), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, "bin")
	if err = os.Symlink(release, bin); err != nil {
		t.Fatal(err)
	}
	return activation.Installation{Channel: "homebrew", Bin: bin}, filepath.Join(release, "delegate")
}

func paused(i activation.Installation) activation.State {
	return activation.State{Bindings: []activation.Binding{{Root: root, Installation: i}}, Change: &activation.Change{Phase: activation.Granted, Installation: i, Roots: []string{root}}}
}

func TestWhichReleaseShowsTheTask(t *testing.T) {
	chosen, selected := installed(t, "1.2.0")
	launcher := entry.Selection{Self: "/cellar/delegate", Installation: chosen}
	for name, test := range map[string]struct {
		current entry.Selection
		state   activation.State
		version string
		want    string
	}{
		"same version":         {launcher, activation.State{}, "1.2.0", selected},
		"newer selection":      {launcher, activation.State{}, "1.1.9", selected},
		"older selection":      {launcher, activation.State{}, "1.3.0", ""},
		"already selected":     {entry.Selection{Self: selected, Installation: chosen}, activation.State{}, "1.2.0", ""},
		"nothing selected yet": {entry.Selection{Self: "/cellar/delegate", Installation: activation.Installation{Bin: filepath.Join(t.TempDir(), "bin")}}, activation.State{}, "1.2.0", ""},
		"unfinished update":    {launcher, paused(chosen), "1.2.0", ""},
		"development build":    {entry.Selection{Self: "/work/bin/delegate"}, activation.State{}, "dev", ""},
	} {
		if got, err := Release(test.current, test.state, root, test.version); err != nil || got != test.want {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}

func TestOnlyTheSelectedReleaseStartsTasks(t *testing.T) {
	chosen, selected := installed(t, "1.2.0")
	other, _ := installed(t, "1.2.0")
	bound := activation.State{Bindings: []activation.Binding{{Root: root, Installation: chosen}}}
	for name, test := range map[string]struct {
		current entry.Selection
		state   activation.State
		want    error
	}{
		"selected":           {entry.Selection{Self: selected, Installation: chosen}, bound, nil},
		"development build":  {entry.Selection{Self: "/work/bin/delegate"}, bound, nil},
		"launcher":           {entry.Selection{Self: "/cellar/delegate", Installation: chosen}, bound, ErrUnselected},
		"root not used yet":  {entry.Selection{Self: selected, Installation: chosen}, activation.State{}, ErrUnselected},
		"other installation": {entry.Selection{Self: selected, Installation: other}, bound, ErrUnselected},
		"unfinished update":  {entry.Selection{Self: selected, Installation: chosen}, paused(chosen), ErrPaused},
	} {
		if err := MayStart(test.current, test.state, root); !errors.Is(err, test.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
