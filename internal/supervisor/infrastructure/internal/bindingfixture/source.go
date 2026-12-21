package bindingfixture

import (
	"strings"
	"testing"

	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func SavedBindingSourceFixture(t *testing.T, kind infrabinding.SavedBindingKind) (infrabinding.SavedBindingSource, supervisorref.SupervisorRef) {
	t.Helper()
	binding := supervisorref.SupervisorRef{
		ClientExecutable: "/custody/client", DaemonExecutable: "/custody/daemon",
		ClientSHA256: strings.Repeat("c", 64), DaemonSHA256: strings.Repeat("d", 64),
		ConfigPath: "/state/supervisor.yml", ConfigDigest: strings.Repeat("e", 64),
		Endpoint: "unix:/state/supervisor.socket", ObservedVersion: "4.0.0",
	}
	digest, err := infrabinding.SavedBindingDigest(binding)
	if err != nil {
		t.Fatal(err)
	}
	source := infrabinding.SavedBindingSource{RootID: strings.Repeat("a", 32), Kind: kind, OwnerID: strings.Repeat("b", 32), BindingSHA256: digest}
	if kind == infrabinding.SavedBindingTaskStop {
		source.RecordID = strings.Repeat("c", 32)
	}
	return source, binding
}
