package leasefixture

import (
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/fixturepath"
)

func Path(t *testing.T) string {
	t.Helper()
	dir := fixturepath.TempDir(t)
	return filepath.Join(dir, "instance.lock")
}
