package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestBindPrivateRejectsMalformedSupervisorBindingBeforeStart(t *testing.T) {
	base := testsupport.CanonicalTemp(t)
	stateRoot := filepath.Join(base, "state")
	rootfixture.WriteState(t, stateRoot)
	privateBase := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := os.MkdirAll(privateBase, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(identityrecord.BindingPath(stateRoot), 0o700); err != nil {
		t.Fatal(err)
	}
	clientPath := filepath.Join(base, "pueue")
	daemonPath := filepath.Join(base, "pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, daemonPath, supervisorfixture.Daemon)
	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: 5 * time.Second}
	if _, err := BindPrivate(context.Background(), clientPath, daemonPath, stateRoot, options); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("bootstrap accepted malformed supervisor binding: %v", err)
	}
	if _, err := os.Stat(filepath.Join(privateBase, "ready")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("daemon started despite malformed supervisor binding: %v", err)
	}
	if _, err := os.Stat(filepath.Join(privateBase, "daemon-started")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("daemon launch marker exists after malformed supervisor binding: %v", err)
	}
}

func TestPrivateDaemonIdentityReplacementKeepsOtherRecordsCreateOnce(t *testing.T) {
	base := filepath.Join(testsupport.CanonicalTemp(t), "supervisor")
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	identityPath := identityrecord.DaemonPath(base)
	if err := recordfile.Publish(base, identityPath, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := recordfile.Publish(base, identityPath, []byte("second")); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("create-once publisher accepted replacement: %v", err)
	}
	// The conflicting loser still removes its own stage.
	if stages, err := filepath.Glob(filepath.Join(base, recordfile.StagePrefix+"*")); err != nil || len(stages) != 0 {
		t.Fatalf("conflicting publication left stages %v: %v", stages, err)
	}
	if err := replacePrivateDaemonIdentityRecord(base, []byte("second")); err != nil {
		t.Fatalf("deliberate record replacement failed: %v", err)
	}
	data, err := os.ReadFile(identityPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "second" {
		t.Fatalf("replacement record=%q, want second", data)
	}
}

func TestStartDaemonRejectsNonExecutableBeforeStart(t *testing.T) {
	base := testsupport.CanonicalTemp(t)
	daemonPath := filepath.Join(base, "pueued")
	if err := os.WriteFile(daemonPath, []byte("#!/bin/sh\nexit 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	called := false
	guard := daemonStartGuardFunc(func(context.Context, string, func() error) error { called = true; return nil })
	if err := startDaemon(t.Context(), base, daemonPath, filepath.Join(base, "pueue.yml"), base, Options{DaemonStartGuard: guard}); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("non-executable daemon accepted: %v", err)
	}
	if called {
		t.Fatal("invalid metadata reached native start authority")
	}
}

func TestRecoverPrivateRejectsDeletedConfigBeforeRestart(t *testing.T) {
	base := testsupport.CanonicalTemp(t)
	stateRoot := filepath.Join(base, "state")
	rootfixture.WriteState(t, stateRoot)
	clientPath := filepath.Join(base, "pueue")
	daemonPath := filepath.Join(base, "pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, daemonPath, supervisorfixture.Daemon)

	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: 5 * time.Second}
	first, err := BindPrivate(context.Background(), clientPath, daemonPath, stateRoot, options)
	if err != nil {
		t.Fatal(err)
	}
	configPath := first.Binding().ConfigPath
	if err = os.Remove(configPath); err != nil {
		t.Fatal(err)
	}
	recovery, err := AttemptPrivateRecovery(context.Background(), stateRoot, first.Binding(), clientPath, daemonPath, options)
	assertPrivateRecoveryHasNoResult(t, recovery)
	if !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("recovery accepted a deleted saved config: result=%+v err=%v", recovery, err)
	}
	if _, err = os.Stat(configPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recovery recreated a deleted saved config: %v", err)
	}
	log, err := os.ReadFile(filepath.Join(stateRoot, privatepath.SupervisorDirectory, "daemon-started"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(log), "started\n"); got != 1 {
		t.Fatalf("private daemon restarted after stale binding rejection %d times, want 1: %q", got, log)
	}
}

func TestBindPrivateSerializesConcurrentBootstrap(t *testing.T) {
	base := testsupport.CanonicalTemp(t)
	stateRoot := filepath.Join(base, "state")
	rootfixture.WriteState(t, stateRoot)
	clientPath := filepath.Join(base, "pueue")
	daemonPath := filepath.Join(base, "pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, daemonPath, supervisorfixture.Daemon)

	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout}
	clients := make(chan *Client, 2)
	errorsFound := make(chan error, 2)
	var group sync.WaitGroup
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			client, err := BindPrivate(context.Background(), clientPath, daemonPath, stateRoot, options)
			if err != nil {
				errorsFound <- err
				return
			}
			clients <- client
		}()
	}
	group.Wait()
	close(clients)
	close(errorsFound)
	for err := range errorsFound {
		t.Fatal(err)
	}
	if got := len(clients); got != 2 {
		t.Fatalf("concurrent private binds returned %d clients, want 2", got)
	}
	log, err := os.ReadFile(filepath.Join(stateRoot, privatepath.SupervisorDirectory, "daemon-started"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(log), "started\n"); got != 1 {
		t.Fatalf("private daemon was started %d times, want one: %q", got, log)
	}
}

func seedPrivateDaemonIdentity(t *testing.T, base, clientPath, daemonPath string) {
	t.Helper()
	resolution, err := pathcontext.FromEnvironment(os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	configPath, _, err := ensurePrivateConfigContext(t.Context(), filepath.Dir(base), resolution, allowPrivateGenerationForTest{}, "")
	if err != nil {
		t.Fatal(err)
	}
	client := &Client{runtimeBinding: supervisorref.SupervisorRef{ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1, ClientExecutable: supervisorfixture.CanonicalExecutable(t, clientPath), ConfigPath: configPath, ObservedVersion: testsupport.FixtureVersion}, options: Options{Resolution: &resolution}}
	binding, err := client.readBinding()
	if err != nil {
		t.Fatal(err)
	}
	binding.DaemonExecutable = supervisorfixture.CanonicalExecutable(t, daemonPath)
	if err = publishPrivateDaemonIdentity(base, binding); err != nil {
		t.Fatal(err)
	}
	if err = clearPrivateBootstrapPending(filepath.Dir(base)); err != nil {
		t.Fatal(err)
	}
}
