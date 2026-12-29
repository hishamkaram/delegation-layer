package pueue

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestCommandUsesBoundedEnvironmentForNilOptions(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin")
	const secret = "pueue-command-secret-sentinel"
	t.Setenv("DLP_PUEUE_SECRET_SENTINEL", secret)

	client := &Client{
		binding:        supervisorref.SupervisorRef{ClientExecutable: "/fixture/pueue", ConfigPath: "/fixture/pueue.yml"},
		runtimeBinding: supervisorref.SupervisorRef{ClientExecutable: "/fixture/pueue", ConfigPath: "/fixture/pueue.yml"},
		options:        Options{ObservationTimeout: time.Second},
	}
	cmd, err := client.prepareCommand("--version")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cmd.Args, []string{"/fixture/pueue", "-c", "/fixture/pueue.yml", "--version"}) {
		t.Fatalf("wrong prepared command argv: %q", cmd.Args)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Dir != cwd {
		t.Fatalf("wrong prepared command directory: got=%q want=%q", cmd.Dir, cwd)
	}
	environment := make(map[string]string, len(cmd.Env))
	for _, entry := range cmd.Env {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			t.Fatalf("malformed prepared command environment entry: %q", entry)
		}
		environment[key] = value
	}
	if environment["HOME"] != home || environment["PATH"] != "/usr/bin:/bin" {
		t.Fatalf("prepared command lost required control environment: %v", environment)
	}
	if _, present := environment["DLP_PUEUE_SECRET_SENTINEL"]; present || strings.Contains(strings.Join(cmd.Env, "\x00"), secret) {
		t.Fatal("prepared command received unrelated ambient secret sentinel")
	}
}

func TestPrepareCommandPreservesExplicitEmptyEnvironment(t *testing.T) {
	client := &Client{
		binding:        supervisorref.SupervisorRef{ClientExecutable: "/fixture/pueue", ConfigPath: "/fixture/pueue.yml"},
		runtimeBinding: supervisorref.SupervisorRef{ClientExecutable: "/fixture/pueue", ConfigPath: "/fixture/pueue.yml"},
		options:        Options{Environment: []string{}},
	}
	cmd, err := client.prepareCommand("status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Env == nil || len(cmd.Env) != 0 {
		t.Fatalf("prepared command changed explicit empty environment: %#v", cmd.Env)
	}
	if !slices.Equal(cmd.Args, []string{"/fixture/pueue", "-c", "/fixture/pueue.yml", "status", "--json"}) {
		t.Fatalf("wrong prepared command argv for explicit empty environment: %q", cmd.Args)
	}
}

func TestDefaultEnvironmentRejectsFreshResolutionDrift(t *testing.T) {
	firstHome := filepath.Join(t.TempDir(), "home-one")
	t.Setenv("HOME", firstHome)
	if runtime.GOOS == "linux" {
		t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "data-one"))
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "config-one"))
		t.Setenv("XDG_RUNTIME_DIR", filepath.Join(t.TempDir(), "runtime-one"))
	}
	resolution, err := pathcontext.Current()
	if err != nil {
		t.Fatal(err)
	}
	client := &Client{options: Options{Resolution: &resolution}}

	t.Setenv("HOME", filepath.Join(t.TempDir(), "home-two"))
	if runtime.GOOS == "linux" {
		t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "data-two"))
	}
	if _, err := client.resolution(); !errors.Is(err, protocol.ErrConfiguration) {
		t.Fatalf("fresh HOME/XDG drift was accepted: %v", err)
	}
}

const (
	ownerMarkerKey      = "LANG"
	ownerInheritedValue = "issue91-inherited-marker"
	ownerSuppliedValue  = "issue91-supplied-marker"
)

func TestControlOwnerChildEnvironmentFollowsCommandEnvironment(t *testing.T) {
	t.Setenv(ownerMarkerKey, ownerInheritedValue)
	for _, tc := range []struct {
		name        string
		environment []string
		want        string
	}{
		{name: "nil inherits the caller environment", environment: nil, want: ownerInheritedValue},
		{name: "explicit empty stays empty", environment: []string{}, want: "unset"},
		{name: "supplied values pass through", environment: []string{ownerMarkerKey + "=" + ownerSuppliedValue}, want: ownerSuppliedValue},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executable := testsupport.FiniteExecutable(t, "printf '%s' \"${"+ownerMarkerKey+"-unset}\"")
			command := exec.Command(executable)
			command.Dir = filepath.Dir(executable)
			command.Env = tc.environment
			pending := startControlOwnerTest(t, command, "ffffffffffffffffffffffffffffffff", "")
			awaitControlOwnerTest(t, pending)
			result, err := transport.ObserveCommand(t.Context(), pending, hanglimit.Duration)
			if err != nil {
				t.Fatalf("external owner result: %+v: %v", result, err)
			}
			if got := string(result.Stdout); got != tc.want {
				t.Fatalf("command observed marker %q, want %q", got, tc.want)
			}
		})
	}
}

func TestControlOwnerEnvironmentOwnsItsCopy(t *testing.T) {
	environment := []string{ownerMarkerKey + "=" + ownerSuppliedValue}
	executable := testsupport.FiniteExecutable(t, "printf '%s' \"${"+ownerMarkerKey+"-unset}\"")
	command := exec.Command(executable)
	command.Dir = filepath.Dir(executable)
	command.Env = environment
	pending := startControlOwnerTest(t, command, "ffffffffffffffffffffffffffffffff", "")
	environment[0] = ownerMarkerKey + "=mutated-after-start"
	awaitControlOwnerTest(t, pending)
	result, err := transport.ObserveCommand(t.Context(), pending, hanglimit.Duration)
	if err != nil {
		t.Fatalf("external owner result: %+v: %v", result, err)
	}
	if got := string(result.Stdout); got != ownerSuppliedValue {
		t.Fatalf("command observed marker %q after caller mutation, want %q", got, ownerSuppliedValue)
	}
}
