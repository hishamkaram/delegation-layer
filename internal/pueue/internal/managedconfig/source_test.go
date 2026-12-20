package managedconfig

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/configpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	protocolconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
	"github.com/hishamkaram/delegation-layer/internal/pueue/terminalcallback"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

func TestPrivateConfigBytesRemainCompatible(t *testing.T) {
	const base = "/state/.supervisor"
	got := YAML(base, base+"/run/pueue.sock")
	want := `client:
  show_confirmation_questions: false
shared:
  pueue_directory: "/state/.supervisor/data"
  runtime_directory: "/state/.supervisor/run"
  alias_file: "/state/.supervisor/aliases.yml"
  use_unix_socket: true
  unix_socket_path: "/state/.supervisor/run/pueue.sock"
  unix_socket_permissions: 448
  pid_path: "/state/.supervisor/run/pueue.pid"
  shared_secret_path: "/state/.supervisor/data/shared_secret"
daemon:
  callback: "/state/.supervisor/delegate-terminal-event-v1 --terminal-event --root /state --pueue-id '{{id}}' --exit-code '{{exit_code}}'"
  shell_command:
    - "/bin/sh"
    - "-c"
    - "{{ pueue_command_string }}"
`
	if got != want {
		t.Fatalf("private config bytes changed:\n got: %q\nwant: %q", got, want)
	}
}

func TestPrivateTerminalEventConfigRequiresExactCallback(t *testing.T) {
	base := filepath.Join(testsupport.CanonicalTemp(t), "state", privatepath.SupervisorDirectory)
	config, err := protocolconfig.ParseConfig([]byte(YAML(base, filepath.Join(base, "run", "pueue.sock"))))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := configpath.Resolve(config, testsupport.FixedResolution())
	if err != nil {
		t.Fatal(err)
	}
	if !terminalcallback.Configured(base, resolved.Daemon.Callback) {
		t.Fatalf("generated private callback = %q, want exact event contract", valueOrEmpty(resolved.Daemon.Callback))
	}
	if err = resolved.ValidateIsolation(base); err != nil {
		t.Fatalf("generated private callback did not validate: %v", err)
	}
	callback := *resolved.Daemon.Callback + " unexpected"
	resolved.Daemon.Callback = &callback
	if err = resolved.ValidateIsolation(base); !errors.Is(err, protocol.ErrConfiguration) {
		t.Fatalf("unexpected callback validated: %v", err)
	}
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
