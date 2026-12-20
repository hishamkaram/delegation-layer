package schedulequeue

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Required config and saved binding are owned fixture data. Derived data/run
// directories are absent, so the real read-only probe needs routing. No daemon
// or provider is launched; the recording port returns the actual borrowed Store.
func PrivateBinding(t *testing.T, store *taskdir.Store) supervisorref.SupervisorRef {
	t.Helper()
	writeConfig(t, store.Root)
	bundle := supervisorfixturepaths.CanonicalTempDir(t)
	clientPath, daemonPath := filepath.Join(bundle, "pueue"), filepath.Join(bundle, "pueued")
	const clientBody = "#!/bin/sh\nprintf 'pueue 4.0.4\\n'\n"
	const daemonBody = "#!/bin/sh\nexit 99\n"
	supervisorfixtureexecutable.WriteExecutable(t, clientPath, clientBody)
	supervisorfixtureexecutable.WriteExecutable(t, daemonPath, daemonBody)
	client, err := pueue.Bind(t.Context(), clientPath, supervisorroot.ConfigPath(store.Root), pueue.Options{Environment: []string{}})
	if client != nil {
		t.Cleanup(func() {
			if closeErr := client.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	binding := client.Binding()
	binding.DaemonExecutable = daemonPath
	if err = supervisorref.ValidateFreshSupervisorRef(binding); err != nil {
		t.Fatal(err)
	}
	return binding
}

func writeConfig(t *testing.T, root string) {
	t.Helper()
	base := filepath.Dir(supervisorroot.ConfigPath(root))
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	type privateShared struct {
		PueueDirectory   string `json:"pueue_directory"`
		RuntimeDirectory string `json:"runtime_directory"`
		UnixSocketPath   string `json:"unix_socket_path"`
		AliasFile        string `json:"alias_file"`
		PIDPath          string `json:"pid_path"`
		SharedSecretPath string `json:"shared_secret_path"`
		DaemonCert       string `json:"daemon_cert"`
		DaemonKey        string `json:"daemon_key"`
		Permissions      uint32 `json:"unix_socket_permissions"`
	}
	config, err := controlrecord.MarshalCanonical(struct {
		Shared privateShared `json:"shared"`
		Daemon struct {
			ShellCommand []string `json:"shell_command"`
		} `json:"daemon"`
	}{Shared: privateShared{PueueDirectory: filepath.Join(base, "data"), RuntimeDirectory: filepath.Join(base, "run"), UnixSocketPath: filepath.Join(base, "socket"), AliasFile: filepath.Join(base, "aliases.yml"), PIDPath: filepath.Join(base, "run", "pueue.pid"), SharedSecretPath: filepath.Join(base, "data", "shared_secret"), DaemonCert: filepath.Join(base, "data", "certs", "daemon.cert"), DaemonKey: filepath.Join(base, "data", "certs", "daemon.key"), Permissions: 0o700}, Daemon: struct {
		ShellCommand []string `json:"shell_command"`
	}{[]string{"/bin/sh", "-c", "{{ pueue_command_string }}"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(supervisorroot.ConfigPath(root), config, 0o600); err != nil {
		t.Fatal(err)
	}
}
