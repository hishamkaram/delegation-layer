package recovery

import (
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	fixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
)

func TestRecoveryCandidateKeepsRecordedPairBeforeUnusedInventory(t *testing.T) {
	fixture := controlfixture.NewSavedControlFixture(t)
	saved := controlfixture.LegacyRawControlPair(t, fixture)
	if err := os.WriteFile(saved.ClientExecutable, []byte(controlfixture.ParentMigrationClient+"\n# updated client\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixture.Store.Root, ".supervisor", "pueue-pair.json"), []byte("damaged unused inventory"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, daemon, err := ResolveRecoveryPrivateSupervisorExecutables(fixture.Store.Root, saved, installation.ExecutableLookup{InitialExecutable: "/unavailable-installation/pueue"})
	if err != nil || client != saved.ClientExecutable || daemon != saved.DaemonExecutable {
		t.Fatalf("recorded candidate was replaced or unused inventory read: (%q,%q,%v)", client, daemon, err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("candidate selection changed state")
	}
}

func TestRecoveryCandidateUsesCapturedPATHWithoutOverridingInitialChoice(t *testing.T) {
	fixture := controlfixture.NewSavedControlFixture(t)
	saved := fixture.Target
	saved.ClientExecutable = filepath.Join(fixture.Store.Root, "missing-recorded", "pueue")
	saved.DaemonExecutable = filepath.Join(fixture.Store.Root, "missing-recorded", "pueued")
	available := fixturepaths.CanonicalTempDir(t)
	clientPath, daemonPath := filepath.Join(available, "pueue"), filepath.Join(available, "pueued")
	fixtureexecutable.WriteExecutable(t, clientPath, "captured PATH client")
	fixtureexecutable.WriteExecutable(t, daemonPath, "captured PATH daemon")
	lookup := installation.ExecutableLookup{Environment: []string{"PATH=" + available}}
	client, daemon, err := ResolveRecoveryPrivateSupervisorExecutables(fixture.Store.Root, saved, lookup)
	if err != nil || client != clientPath || daemon != daemonPath {
		t.Fatalf("canonical PATH selection changed: (%q,%q,%v)", client, daemon, err)
	}
	lookup.InitialExecutable = filepath.Join(fixture.Store.Root, "missing-installation", "pueue")
	client, daemon, err = ResolveRecoveryPrivateSupervisorExecutables(fixture.Store.Root, saved, lookup)
	if err == nil || client != "" || daemon != "" {
		t.Fatalf("PATH overrode the selected installation: (%q,%q,%v)", client, daemon, err)
	}
}

// Legacy installations record executable paths outside managed state custody.
// The canonical native/protocol handshake verifies behavior, never executable bytes.
