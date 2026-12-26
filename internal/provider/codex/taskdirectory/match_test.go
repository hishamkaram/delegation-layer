package taskdirectory_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/codex/taskdirectory"
)

func TestMatcherIdentifiesTheTaskDirectory(t *testing.T) {
	directory := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(directory, alias); err != nil {
		t.Fatal(err)
	}
	// From here "." names the task directory, but only for this process.
	t.Chdir(directory)
	matches := taskdirectory.Matcher(directory)
	for name, test := range map[string]struct {
		reported string
		want     bool
	}{
		"same path":         {directory, true},
		"another path":      {alias, true},
		"another directory": {t.TempDir(), false},
		"parent directory":  {filepath.Dir(directory), false},
		"missing directory": {filepath.Join(directory, "missing"), false},
		"relative path":     {".", false},
		"no path":           {"", false},
	} {
		if got := matches(test.reported); got != test.want {
			t.Errorf("%s %q matched=%t, want %t", name, test.reported, got, test.want)
		}
	}
	// A task directory that no longer exists still matches its own exact path.
	missing := filepath.Join(directory, "missing")
	if !taskdirectory.Matcher(missing)(missing) {
		t.Error("exact path did not match")
	}
}
