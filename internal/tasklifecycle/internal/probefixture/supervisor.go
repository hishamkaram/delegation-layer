package probefixture

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
)

// Pueue's existing in-process control owner starts and waits for this finite
// fixture. It has no daemon, and accepts only the version probe needed before
// durable creation; it cannot add work or invoke the inert provider/runner.
func Supervisor(t *testing.T, base string) (string, string) {
	t.Helper()
	executable, configPath := filepath.Join(base, "pueue"), filepath.Join(base, "pueue.json")
	supervisorfixtureexecutable.WriteExecutable(t, executable, `#!/bin/sh
set -eu
case "${3-}" in
  --version) printf '%s\n' 'pueue 4.0.4' ;;
  *) exit 64 ;;
esac
`)
	config := struct {
		Shared map[string]string `json:"shared"`
	}{Shared: map[string]string{}}
	for _, name := range []string{"pueue_directory", "runtime_directory", "unix_socket_path", "alias_file", "pid_path", "shared_secret_path", "daemon_cert", "daemon_key"} {
		config.Shared[name] = filepath.Join(base, name)
	}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return executable, configPath
}
