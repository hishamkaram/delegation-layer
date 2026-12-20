package controlfixture

import (
	"path/filepath"
	"strings"
	"testing"

	fixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func LegacyRawControlPair(t *testing.T, fixture ParentMigrationFixture) supervisorref.SupervisorRef {
	t.Helper()
	saved := fixture.Target
	directory := fixturepaths.CanonicalTempDir(t)
	fixtureexecutable.WriteExecutable(t, filepath.Join(directory, "pueue"), ParentMigrationClient+"\n# legacy installed client\n")
	fixtureexecutable.WriteExecutable(t, filepath.Join(directory, "pueued"), "#!/bin/sh\nexit 0\n")
	saved.ExecutableIdentity = ""
	saved.ClientSHA256, saved.DaemonSHA256 = strings.Repeat("a", 64), strings.Repeat("b", 64)
	saved.ClientExecutable, saved.DaemonExecutable = filepath.Join(directory, "pueue"), filepath.Join(directory, "pueued")
	return saved
}
