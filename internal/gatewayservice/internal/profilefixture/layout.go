package profilefixture

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

const RuntimePath = "/usr/local/bin:/usr/bin:/bin"

type Layout struct{ Profile, Executable, Units string }

func New(t *testing.T) Layout {
	t.Helper()
	root, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(root, "private-profile")
	if err = os.Mkdir(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	executable, err := verifiedexec.LocatePath("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	return Layout{Profile: profile, Executable: executable, Units: filepath.Join(root, "units")}
}
