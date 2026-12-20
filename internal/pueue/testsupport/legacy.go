package testsupport

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func LegacyRef(t *testing.T) (string, supervisorref.SupervisorRef) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	return root, supervisorref.SupervisorRef{
		ClientExecutable:     filepath.Join(root, ".supervisor", "pueue-pair-"+strings.Repeat("a", 64), "pueue"),
		ClientSHA256:         strings.Repeat("b", 64),
		DaemonExecutable:     filepath.Join(root, ".supervisor", "pueue-pair-"+strings.Repeat("a", 64), "pueued"),
		DaemonSHA256:         strings.Repeat("c", 64),
		ResolvedConfigSHA256: strings.Repeat("d", 64),
		Endpoint:             "unix:" + filepath.Join(root, "run", "p.sock"),
		ConfigPath:           filepath.Join(root, ".supervisor", "pueue.yml"),
		ConfigDigest:         strings.Repeat("e", 64), ObservedVersion: "pueue 4.0.4",
	}
}
