package runnerpath

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
)

func TestOwnerEntryFixtureCanonicalizesExecutableAlias(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(executable)
	if err != nil {
		t.Fatal(err)
	}
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(directory, "test-image")
	if err = os.Symlink(canonical, alias); err != nil {
		t.Fatal(err)
	}
	if resolved := fixturepaths.CanonicalPath(t, alias); resolved != canonical {
		t.Fatal("fixture did not select the installed native path")
	}
	if err = Validate(alias, canonical); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(directory, "other-installed-runner")
	if err = os.WriteFile(other, []byte("original fixture source\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = Validate(alias, other); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("different installed target accepted: %v", err)
	}
}
