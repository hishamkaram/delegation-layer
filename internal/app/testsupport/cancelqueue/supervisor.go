package cancelqueue

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	pueueenv "github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Fixture struct {
	owner             *componentfixture.Owner
	root              string
	initialExecutable string
	commandLog        string
	statusPath        string
	options           pueue.Options
	supervisor        *pueue.Client
}

func New(t *testing.T) Fixture {
	t.Helper()
	return newFixture(t, false)
}

// NewForUpgrade uses BindPrivate's canonical migration-compatible paths.
// New retains the historical transport used to test ordinary cancellation.
func NewForUpgrade(t *testing.T) Fixture {
	t.Helper()
	return newFixture(t, true)
}

func newFixture(t *testing.T, canonical bool) Fixture {
	t.Helper()
	owner := componentfixture.New(t, componentfixture.Finite)
	stateRoot := owner.Root()
	store, err := taskdir.InitStore(stateRoot)
	owner.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	supervisorDir := filepath.Join(stateRoot, ".supervisor")
	if directoryErr := os.MkdirAll(supervisorDir, 0o700); directoryErr != nil {
		t.Fatal(directoryErr)
	}
	bundleDir := t.TempDir()
	clientPath := filepath.Join(bundleDir, "pueue")
	daemonPath := filepath.Join(bundleDir, "pueued")
	initialExecutable := filepath.Join(bundleDir, "delegate")
	commandLog := filepath.Join(t.TempDir(), "pueue-commands.log")
	statusPath := filepath.Join(t.TempDir(), "pueue-status.json")
	execfixture.WriteExecutable(t, clientPath, "#!/bin/sh\nset -eu\ncommand=\nfor arg in \"$@\"; do\n  case \"$arg\" in\n    --version|status|parallel|remove|kill) command=$arg ;;\n  esac\ndone\nprintf '%s\\n' \"$command\" >> \"$FAKE_COMMAND_LOG\"\ncase \"$command\" in\n  --version) printf '%s\\n' 'pueue 4.0.4' ;;\n  status) cat \"$FAKE_STATUS_PATH\" ;;\n  parallel) ;;\n  remove|kill) ;;\n  *) exit 64 ;;\nesac\n")
	execfixture.WriteExecutable(t, daemonPath, "#!/bin/sh\nexit 0\n")
	execfixture.WriteExecutable(t, initialExecutable, "#!/bin/sh\nexit 0\n")
	if !canonical {
		writeLegacyConfig(t, stateRoot, supervisorDir)
	}
	options := pueue.Options{
		// This test exercises cancellation while optional queue repair is busy.
		// Use the production observation window so scheduler contention under
		// -race cannot turn that separate invariant into a false failure.
		ObservationTimeout: pueue.DefaultObservationTimeout,
		Environment: append(pueueenv.Default(),
			"FAKE_COMMAND_LOG="+commandLog, "FAKE_STATUS_PATH="+statusPath),
	}
	testfile.Write(t, statusPath, []byte(`{"tasks":{},"groups":{}}`))
	supervisor, err := owner.BindPrivate(t.Context(), clientPath, daemonPath, options)
	if err != nil {
		t.Fatal(err)
	}
	owner.Listen(t, supervisor.Binding().Endpoint)
	return Fixture{
		owner:             owner,
		root:              stateRoot,
		initialExecutable: initialExecutable,
		commandLog:        commandLog,
		statusPath:        statusPath,
		options:           options,
		supervisor:        supervisor,
	}
}

func (fixture Fixture) Root() string              { return fixture.root }
func (fixture Fixture) Options() pueue.Options    { return fixture.options }
func (fixture Fixture) InitialExecutable() string { return fixture.initialExecutable }
func (fixture Fixture) CommandLog() string        { return fixture.commandLog }

func (fixture Fixture) PublishReady(t *testing.T) {
	t.Helper()
	stateRoot := fixture.root
	waitsBefore := len(fixture.owner.DaemonWaits())
	if err := pueue.WithBootstrapLockContext(t.Context(), stateRoot, func(ctx context.Context) error {
		return fixture.supervisor.StartPrivate(ctx, stateRoot)
	}); err != nil {
		t.Fatalf("publish already-ready private generation: %v", err)
	}
	published, found, err := bindingrecord.Read(stateRoot)
	if err != nil || !found || published != fixture.supervisor.Binding() {
		t.Fatalf("ready fixture has no exact published generation: found=%t binding=%+v err=%v", found, published, err)
	}
	if complete, completeErr := generationhistory.Complete(stateRoot, published); completeErr != nil || !complete {
		t.Fatalf("ready fixture generation is incomplete: complete=%t err=%v", complete, completeErr)
	}
	if waitsAfter := len(fixture.owner.DaemonWaits()); waitsAfter != waitsBefore {
		t.Fatalf("ready generation publication started a daemon: Wait count %d -> %d", waitsBefore, waitsAfter)
	}
}

func writeLegacyConfig(t *testing.T, stateRoot, supervisorDir string) {
	t.Helper()
	configPath := supervisorroot.ConfigPath(stateRoot)
	configData, err := json.Marshal(map[string]any{"shared": map[string]string{
		"pueue_directory":    filepath.Join(supervisorDir, "data"),
		"runtime_directory":  filepath.Join(supervisorDir, "runtime"),
		"unix_socket_path":   filepath.Join(supervisorDir, "s"),
		"alias_file":         filepath.Join(supervisorDir, "aliases"),
		"pid_path":           filepath.Join(supervisorDir, "runtime", "pueue.pid"),
		"shared_secret_path": filepath.Join(supervisorDir, "secret"),
		"daemon_cert":        filepath.Join(supervisorDir, "cert"),
		"daemon_key":         filepath.Join(supervisorDir, "key"),
	}, "daemon": map[string]any{
		"shell_command": []string{"/bin/sh", "-c", "{{ pueue_command_string }}"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(configPath, configData, 0o600); err != nil {
		t.Fatal(err)
	}
}

// ClearRows models the independent queue observation after a successful
// removal. Neither command acceptance nor a stored stop proves this alone.
func (fixture Fixture) ClearRows(t *testing.T) {
	t.Helper()
	testfile.Write(t, fixture.statusPath, []byte(`{"tasks":{},"groups":{}}`))
}
