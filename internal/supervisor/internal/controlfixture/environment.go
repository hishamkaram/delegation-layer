package controlfixture

import (
	"os"
	"path/filepath"
	"testing"
)

type SnapshotSharedConfig struct {
	PueueDirectory   string `json:"pueue_directory"`
	RuntimeDirectory string `json:"runtime_directory"`
	UnixSocketPath   string `json:"unix_socket_path"`
	AliasFile        string `json:"alias_file"`
	PIDPath          string `json:"pid_path"`
	SharedSecretPath string `json:"shared_secret_path"`
	DaemonCert       string `json:"daemon_cert"`
	DaemonKey        string `json:"daemon_key"`
}

// SnapshotFixtureRoot returns a physical, short, test-owned directory. Binding
// rejects symlinked components (macOS TMPDIR is a /var alias of /private/var)
// and Unix socket paths have a platform length limit, so the default long
// t.TempDir name is not usable for the configured socket path.
func SnapshotFixtureRoot(t *testing.T) string {
	t.Helper()
	created, err := os.MkdirTemp("", "dlp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if removeErr := os.RemoveAll(created); removeErr != nil {
			t.Error(removeErr)
		}
	})
	root, err := filepath.EvalSymlinks(created)
	if err != nil {
		t.Fatal(err)
	}
	return root
}
