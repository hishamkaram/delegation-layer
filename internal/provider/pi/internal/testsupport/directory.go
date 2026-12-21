package testsupport

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
)

func CanonicalTempDir(t *testing.T) string {
	t.Helper()
	path, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return path
}
