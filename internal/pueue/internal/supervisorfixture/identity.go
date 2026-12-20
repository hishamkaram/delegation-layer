package supervisorfixture

import (
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func ReadIdentity(t *testing.T, stateRoot string) migration.DaemonIdentity {
	t.Helper()
	data := fixturefiles.Read(t, identityrecord.DaemonPath(filepath.Join(stateRoot, privatepath.SupervisorDirectory)))
	var identity migration.DaemonIdentity
	if err := controlrecord.DecodeStrict(data, &identity); err != nil {
		t.Fatal(err)
	}
	return identity
}

func AssertBinding(t *testing.T, stateRoot string, binding supervisorref.SupervisorRef) {
	t.Helper()
	identity := ReadIdentity(t, stateRoot)
	if identity != migration.ForBinding(binding) {
		t.Fatalf("private daemon identity does not match binding: identity=%+v binding=%+v", identity, binding)
	}
}

func AssertPair(t *testing.T, stateRoot, daemonPath string) {
	t.Helper()
	wantExecutable := CanonicalExecutable(t, daemonPath)
	got := ReadIdentity(t, stateRoot)
	if got.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 || got.Executable != wantExecutable || got.SHA256 != "" || !migration.LogicalIdentityPresent(got) {
		t.Fatalf("private daemon identity does not match launched pair: got=%+v want installed executable=%q", got, wantExecutable)
	}
}
