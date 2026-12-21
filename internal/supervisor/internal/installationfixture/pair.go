package installationfixture

import (
	"path/filepath"
	"testing"

	fixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
)

func InstalledPairFixture(t *testing.T, clientContents, daemonContents string) (string, string) {
	t.Helper()
	directory := fixturepaths.CanonicalTempDir(t)
	client, daemon := filepath.Join(directory, "pueue"), filepath.Join(directory, "pueued")
	fixtureexecutable.WriteExecutable(t, client, clientContents)
	fixtureexecutable.WriteExecutable(t, daemon, daemonContents)
	return client, daemon
}
