package selectionfixture

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Recorded(t *testing.T) (string, supervisorref.SupervisorRef, installation.ExecutableLookup) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "state")
	binding := supervisorref.SupervisorRef{
		ConfigPath: filepath.Join(root, ".supervisor", "pueue.yml"), ConfigDigest: strings.Repeat("a", 64),
		ResolvedConfigSHA256: strings.Repeat("b", 64), Endpoint: "unix:" + filepath.Join(root, "run", "p.sock"), ObservedVersion: "pueue 4.0.4",
		ClientExecutable: filepath.Join(base, "recorded", "pueue"), ClientSHA256: strings.Repeat("c", 64),
		DaemonExecutable: filepath.Join(base, "recorded", "pueued"), DaemonSHA256: strings.Repeat("d", 64),
	}
	return root, binding, installation.ExecutableLookup{InitialExecutable: filepath.Join(base, "installed", "pueue")}
}
