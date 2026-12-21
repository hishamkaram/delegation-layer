package repairconfig

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/installedpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/ownerpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	protocolconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func TestRepairConfigPublishesBoundManagedImage(t *testing.T) {
	base := testsupport.CanonicalTemp(t)
	source := []byte(configfixture.ConfigYAML(base))
	path := filepath.Join(base, "source.yml")
	if err := os.WriteFile(path, source, 0o600); err != nil {
		t.Fatal(err)
	}
	editor, err := installedpath.Canonical(ownerpath.Executable(t))
	if err != nil {
		t.Fatal(err)
	}
	derived, err := Managed(base, path, taskdigest.ComputeSHA256(source), editor)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(filepath.Base(derived), "pueue-repair-") {
		t.Fatal("repair reused legacy derived config")
	}
	if _, err = Managed(base, path, strings.Repeat("0", 64), editor); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("changed source accepted: %v", err)
	}
}

func TestRepairConfigNeverUsesExternalShell(t *testing.T) {
	base := testsupport.CanonicalTemp(t)
	source := []byte("client: {}\nshared: {}\ndaemon:\n  shell_command: [/unavailable/user-shell, '-c', '{{ pueue_command_string }}']\n  env_vars: {EDITOR: unsafe, DELEGATE_PUEUE_EDIT_ROOT: unsafe}\n")
	path := filepath.Join(base, "external.yml")
	if err := os.WriteFile(path, source, 0o600); err != nil {
		t.Fatal(err)
	}
	editor, err := installedpath.Canonical(ownerpath.Executable(t))
	if err != nil {
		t.Fatal(err)
	}
	derived, err := Managed(base, path, taskdigest.ComputeSHA256(source), editor)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(derived)
	if err != nil {
		t.Fatal(err)
	}
	config, err := protocolconfig.ParseConfig(data)
	if err != nil || config.Daemon.ShellCommand == nil || (*config.Daemon.ShellCommand)[0] != editor || len(config.Daemon.EnvVars) != 0 {
		t.Fatalf("derived repair used user shell/environment: %v %s", err, data)
	}
	unchanged, err := os.ReadFile(path)
	if err != nil || string(unchanged) != string(source) {
		t.Fatal(errors.Join(errors.New("external config changed"), err))
	}
}
