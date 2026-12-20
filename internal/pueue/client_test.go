package pueue

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestWithObservationTimeoutDoesNotChangeBoundClient(t *testing.T) {
	fake := newFakeSupervisor(t, "normal")
	inspection, err := fake.client.WithObservationTimeout(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if inspection.options.ObservationTimeout != time.Minute {
		t.Fatalf("inspection timeout=%s, want %s", inspection.options.ObservationTimeout, time.Minute)
	}
	if fake.client.options.ObservationTimeout != DefaultObservationTimeout {
		t.Fatalf("ordinary timeout changed to %s", fake.client.options.ObservationTimeout)
	}
	if inspection.binding != fake.client.binding || inspection.runtimeBinding != fake.client.runtimeBinding {
		t.Fatal("timeout-scoped client did not retain the bound supervisor identity")
	}
	if _, err = fake.client.WithObservationTimeout(-time.Second); !errors.Is(err, protocol.ErrConfiguration) {
		t.Fatalf("negative timeout was accepted: %v", err)
	}
}

func TestWithCommandEnvironmentKeepsBindingAndPendingOwnerImmutable(t *testing.T) {
	fake := newFakeSupervisor(t, "normal")
	original := slices.Clone(fake.client.options.Environment)
	environment := append(slices.Clone(original), "WORKSPACE_VERIFY_SENTINEL=original")
	command, err := fake.client.WithCommandEnvironment(environment)
	if err != nil {
		t.Fatal(err)
	}
	environment[len(environment)-1] = "WORKSPACE_VERIFY_SENTINEL=changed"
	if !slices.Equal(fake.client.options.Environment, original) || !slices.Contains(command.options.Environment, "WORKSPACE_VERIFY_SENTINEL=original") {
		t.Fatal("derived environment aliases the caller or changes daemon/control defaults")
	}
	if command.Binding() != fake.client.Binding() || command.RuntimeBinding() != fake.client.RuntimeBinding() || command.workOwner != fake.client.workOwner || command.ownsWorkOwner {
		t.Fatal("derived command client changed supervisor identity or work ownership")
	}
	if err = command.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = fake.client.checkVersion(t.Context()); err != nil {
		t.Fatalf("closing a derived client closed the original owner: %v", err)
	}
}

func TestExplicitResolutionMustMatchChildEnvironment(t *testing.T) {
	fake := newFakeSupervisorPaths(t, "ok", "pueue "+testsupport.FixtureVersion)
	resolution, err := pathcontext.Current()
	if err != nil {
		t.Fatal(err)
	}
	changedHome := filepath.Join(t.TempDir(), "different-home")
	environment := append(append([]string{}, fake.environment...), "HOME="+changedHome)
	if _, bindErr := Bind(context.Background(), fake.executable, fake.configPath, Options{Environment: environment, Resolution: &resolution}); !errors.Is(bindErr, protocol.ErrConfiguration) {
		t.Fatalf("accepted resolution for different child environment: %v", bindErr)
	}
	client, err := Bind(context.Background(), fake.executable, fake.configPath, Options{Environment: fake.environment, Resolution: &resolution})
	if err != nil {
		t.Fatal(err)
	}
	if client.Binding().ResolvedConfigSHA256 == "" {
		t.Fatal("matching explicit environment lost resolved binding")
	}
}

func TestFreshBindingDetectsConfigDrift(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	data, err := os.ReadFile(fake.configPath)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if unmarshalErr := json.Unmarshal(data, &document); unmarshalErr != nil {
		t.Fatal(unmarshalErr)
	}
	document["client"] = map[string]any{"dark_mode": true}
	changed, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fake.configPath, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	identity := testIdentity()
	if _, err := fake.client.Reconcile(context.Background(), identity); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("config drift was accepted: %v", err)
	}
}

func TestFreshBindingDetectsUnavailableInstalledExecutable(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	if err := os.Chmod(fake.executable, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := fake.client.Reconcile(context.Background(), testIdentity()); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("executable drift was accepted: %v", err)
	}
}

func TestFreshBindingDetectsResolutionDrift(t *testing.T) {
	fake := newFakeSupervisorPaths(t, "ok", "pueue "+testsupport.FixtureVersion)
	if err := os.WriteFile(fake.configPath, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	bound, err := Bind(context.Background(), fake.executable, fake.configPath, Options{Environment: fake.environment})
	if err != nil {
		t.Fatal(err)
	}
	changed := append(append([]string{}, fake.environment...), "HOME="+filepath.Join(t.TempDir(), "different-home"))
	client, err := NewClient(bound.Binding(), Options{Environment: changed, ObservationTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Ready(context.Background()); err != nil {
		t.Fatalf("saved supervisor resolution was not reused after ambient drift: %v", err)
	}
	if client.Binding().ResolutionOS == "" {
		t.Fatal("admission did not persist supervisor resolution")
	}
}

func TestSavedBindingDoesNotPinWorkingDirectory(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	saved := fake.client.Binding()
	saved.ResolutionCwd = filepath.Join(t.TempDir(), "removed-before-recovery")
	client, err := NewClient(saved, Options{Environment: fake.environment, ObservationTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	current, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	removed := t.TempDir()
	t.Cleanup(func() {
		if chdirErr := os.Chdir(current); chdirErr != nil {
			t.Errorf("restore working directory: %v", chdirErr)
		}
	})
	if err = os.Chdir(removed); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(removed); err != nil {
		t.Fatal(err)
	}
	command, err := client.prepareCommand("status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Dir(client.RuntimeBinding().ConfigPath); command.Dir != want {
		t.Fatalf("saved supervisor command directory=%q, want config directory %q", command.Dir, want)
	}
	if err := client.Ready(context.Background()); err != nil {
		t.Fatalf("saved supervisor binding depended on a removed working directory: %v", err)
	}
}

func TestSavedBindingPreservesExplicitEmptyEnvironment(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	client, err := NewClient(fake.client.Binding(), Options{Environment: []string{}, ObservationTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	command, err := client.prepareCommand("status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if command.Env == nil || len(command.Env) != 0 {
		t.Fatalf("saved binding changed an explicit empty environment: %#v", command.Env)
	}
}

func testIdentity() protocol.Identity {
	return protocol.Identity{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32), SpecSHA256: strings.Repeat("c", 64), MetaSHA256: strings.Repeat("d", 64)}
}

func TestNewClientRequiresEverySavedBindingComponent(t *testing.T) {
	base := testsupport.ValidBinding()
	cases := map[string]func(*supervisorref.SupervisorRef){
		"client executable":           func(ref *supervisorref.SupervisorRef) { ref.ClientExecutable = "" },
		"unknown executable identity": func(ref *supervisorref.SupervisorRef) { ref.ExecutableIdentity = "unknown" },
		"mixed executable identity":   func(ref *supervisorref.SupervisorRef) { ref.ClientSHA256 = strings.Repeat("a", 64) },
		"resolved digest":             func(ref *supervisorref.SupervisorRef) { ref.ResolvedConfigSHA256 = "" },
		"config path":                 func(ref *supervisorref.SupervisorRef) { ref.ConfigPath = "" },
		"config digest":               func(ref *supervisorref.SupervisorRef) { ref.ConfigDigest = "" },
		"endpoint":                    func(ref *supervisorref.SupervisorRef) { ref.Endpoint = "" },
		"version":                     func(ref *supervisorref.SupervisorRef) { ref.ObservedVersion = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			ref := base
			mutate(&ref)
			if _, err := NewClient(ref, Options{}); err == nil {
				t.Fatal("incomplete binding accepted")
			}
		})
	}
}
