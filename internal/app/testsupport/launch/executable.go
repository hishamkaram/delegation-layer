package launch

import (
	"os"
	"testing"

	supervisorfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
)

func Executable(t *testing.T) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return supervisorfixture.CanonicalPath(t, executable)
}
