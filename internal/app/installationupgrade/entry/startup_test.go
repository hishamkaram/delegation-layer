package entry

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
)

func TestUnreadablePackageMetadataPreservesIntactSelectedReleaseOnly(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	base, err := activation.Directory()
	if err != nil {
		t.Fatal(err)
	}
	i := activation.Installation{Channel: "npm", Bin: filepath.Join(base, "npm", "bin"), Source: filepath.Join(home, "missing", "launch.mjs")}
	parent, err := selector.Prepare(i)
	if err != nil {
		t.Fatal(err)
	}
	selected := filepath.Join(parent, "0.14.2-installed")
	if err = os.Mkdir(selected, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"delegate", "delegate-run", "pueue", "pueued"} {
		if err = os.WriteFile(filepath.Join(selected, role), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.Symlink(selected, i.Bin); err != nil {
		t.Fatal(err)
	}
	s := Selection{Self: filepath.Join(selected, "delegate"), Installation: i}
	root := filepath.Join(home, "root")
	start := func() error {
		state, e := activation.Read()
		if e != nil {
			return e
		}
		_, e = s.Startup(t.Context(), state, root)
		return e
	}
	if err = start(); err != nil {
		t.Fatalf("metadata outage blocked the selected installation: %v", err)
	}
	if err = os.Remove(filepath.Join(selected, "delegate-run")); err != nil {
		t.Fatal(err)
	}
	if err = start(); err == nil {
		t.Fatal("failed open on incomplete selection")
	}
}
