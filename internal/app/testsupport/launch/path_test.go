package launch

import (
	"os"
	"path/filepath"
	"testing"

	supervisorfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
)

func TestCanonicalAppTestPathResolvesSymlinkedTempRoot(t *testing.T) {
	base := supervisorfixture.CanonicalTempDir(t)
	target := filepath.Join(base, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(target, alias); err != nil {
		t.Fatal(err)
	}
	if got := supervisorfixture.CanonicalPath(t, alias); got != target {
		t.Fatalf("canonical test path = %q, want %q", got, target)
	}
}
