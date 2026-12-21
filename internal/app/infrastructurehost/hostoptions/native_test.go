package hostoptions_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/hostoptions"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/preparationprobe"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	pueueenv "github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepair "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/pair"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestInfrastructurePreparationBindRetainsStartupHelperWithSelectedClient(t *testing.T) {
	store, original, owner := preparationprobe.New(t)
	configPath := original.Binding().ConfigPath
	base := filepath.Dir(configPath)
	clientB := filepath.Join(owner.Base(), "installation-b", "pueue")
	commandLog := filepath.Join(owner.Base(), "selected-client-commands")
	supervisorfixtureexecutable.WriteExecutable(t, clientB, `#!/bin/sh
set -eu
[ "$#" -eq 3 ]
[ "$1" = -c ]
[ "$3" = --version ]
printf '%s\n' "$3" >> "$FIXTURE_COMMAND_LOG"
printf '%s\n' 'pueue 4.0.4'
`)
	if err := os.WriteFile(commandLog, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	runnerA := filepath.Join(owner.Base(), "installation-a", "delegate-run")
	supervisorfixtureexecutable.WriteExecutable(t, runnerA, "#!/bin/sh\nexit 0\n")
	// The startup snapshot remains A even after that installation is removed.
	artifactsA := infrastartup.Artifacts{Runner: runnerA}
	if err := os.Remove(runnerA); err != nil {
		t.Fatal(err)
	}
	origin, err := infraorigin.NewOrigin(store.Root, store.RootID)
	if err != nil {
		t.Fatal(err)
	}
	selected := infralaunch.LaunchContext{
		Protocol: infraprotocol.RecordProtocolVersion, Root: store.Root, RootID: store.RootID, OS: runtime.GOOS,
		SupervisorExecutable: clientB, ControlEnvironment: []string{"FIXTURE_COMMAND_LOG=" + commandLog}, MaintenanceEnvironment: []string{},
	}
	before := supervisorfixturepair.CapturePairFaultWitness(t, base)
	configBefore := string(testfile.Read(t, configPath))

	// The existing test executable implements the control-owner protocol in
	// place. This establishes that B can complete the same Bind boundary.
	optionsB, _, err := hostoptions.Prepare(origin, infrastartup.Artifacts{Runner: applaunch.Executable(t)}, selected, owner, owner, refusingCallbacks(t))
	if err != nil {
		t.Fatal(err)
	}
	boundB, err := pueue.Bind(t.Context(), selected.SupervisorExecutable, configPath, optionsB)
	owner.OwnClient(boundB, err)
	if err != nil {
		t.Fatalf("bind selected B with available helper: %v", err)
	}
	preparationprobe.RequireCount(t, commandLog, "--version", 1)
	if err = os.WriteFile(commandLog, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	optionsA, observation, err := hostoptions.Prepare(origin, artifactsA, selected, owner, owner, refusingCallbacks(t))
	if err != nil {
		t.Fatal(err)
	}
	boundA, err := pueue.Bind(t.Context(), selected.SupervisorExecutable, configPath, optionsA)
	owner.OwnClient(boundA, err)
	var pathErr *os.PathError
	if !errors.Is(err, os.ErrNotExist) || !errors.Is(err, queueprotocol.ErrBinding) || !errors.As(err, &pathErr) || pathErr.Path != runnerA {
		t.Fatalf("Bind with selected B lost missing startup helper A cause: %v", err)
	}
	preparationprobe.RequireCount(t, commandLog, "--version", 0)
	supervisorfixturepair.AssertPairFaultWitness(t, base, before)
	if string(testfile.Read(t, configPath)) != configBefore || observation.Disposition() != (infradisposition.Disposition{}) {
		t.Fatal("failed helper validation changed config or claimed readiness/Start")
	}
}

func TestInfrastructurePreparationHistoricalBindingUsesAcceptedInstalledClient(t *testing.T) {
	store, original, owner := preparationprobe.New(t)
	wantRuntime := original.RuntimeBinding()
	legacy := original.Binding()
	legacyDirectory := filepath.Join(store.Root, ".supervisor", "pueue-pair-"+strings.Repeat("a", 64))
	legacy.ClientExecutable = filepath.Join(legacyDirectory, "pueue")
	legacy.DaemonExecutable = filepath.Join(legacyDirectory, "pueued")
	legacy.ExecutableIdentity = ""
	// Historical reference data only: neither old program is created or hashed.
	legacy.ClientSHA256, legacy.DaemonSHA256 = strings.Repeat("b", 64), strings.Repeat("c", 64)
	if err := supervisorref.ValidateFreshSupervisorRef(legacy); err != nil {
		t.Fatal(err)
	}
	if !legacyref.IsLegacyStateSupervisorClient(store.Root, legacy) {
		t.Fatal("historical copied-client precondition not established")
	}
	origin, err := infraorigin.NewOrigin(store.Root, store.RootID)
	if err != nil {
		t.Fatal(err)
	}
	selected := infralaunch.LaunchContext{
		Protocol: infraprotocol.RecordProtocolVersion, Root: store.Root, RootID: store.RootID, OS: runtime.GOOS,
		SupervisorExecutable: wantRuntime.ClientExecutable,
		ControlEnvironment:   pueueenv.Default(), MaintenanceEnvironment: []string{},
	}
	options, observation, err := hostoptions.Prepare(origin, infrastartup.Artifacts{Runner: applaunch.Executable(t)}, selected, owner, owner, refusingCallbacks(t))
	if err != nil {
		t.Fatal(err)
	}
	var acceptedClientObserved atomic.Bool
	options.Observer = func(event queueprotocol.CommandEvent) {
		if len(event.Argv) > 0 && event.Argv[0] == selected.SupervisorExecutable {
			acceptedClientObserved.Store(true)
		}
	}
	before := supervisorfixturepair.CapturePairFaultWitness(t, filepath.Dir(legacy.ConfigPath))
	configBefore := string(testfile.Read(t, legacy.ConfigPath))
	client, err := pueue.BindSaved(t.Context(), legacy, options)
	owner.OwnClient(client, err)
	if err != nil {
		t.Fatalf("accepted installed client could not recover historical binding: %v", err)
	}
	if err = client.Ready(t.Context()); err != nil {
		t.Fatal(err)
	}
	if client.Binding() != legacy || client.RuntimeBinding() != wantRuntime {
		t.Fatal("recovery changed historical authority or lost the accepted installed pair")
	}
	if !acceptedClientObserved.Load() || observation.Disposition() != (infradisposition.Disposition{}) {
		t.Fatal("recovery skipped installed transport or claimed a daemon Start")
	}
	if _, err = os.Stat(legacyDirectory); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("historical executable directory was created: %v", err)
	}
	supervisorfixturepair.AssertPairFaultWitness(t, filepath.Dir(legacy.ConfigPath), before)
	if string(testfile.Read(t, legacy.ConfigPath)) != configBefore {
		t.Fatal("read-only recovery changed saved configuration")
	}
}
