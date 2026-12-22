package login

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const operation = "upgrade-v1:0123456789abcdef0123456789abcdef"

func TestTemporaryLoginRecoveryOwnedDefinitionOnly(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	target := filepath.Join(t.TempDir(), "release % $ & test")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(program, filepath.Join(target, "delegate")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = Arm(t.Context(), operation, target); err != nil {
			t.Fatal(err)
		}
	}
	j, err := recovery(runtime.GOOS, operation, target)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(j.directory, j.name)
	checkDefinition(t, path)
	if err = Disarm(t.Context(), operation, filepath.Dir(target)); !errors.Is(err, ErrConflict) {
		t.Fatalf("removed different target: %v", err)
	}
	checkDefinition(t, path)
	for range 2 {
		if err = Disarm(t.Context(), operation, target); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("login change persisted %v", err)
	}
}

func checkDefinition(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(data, []byte("--recover-login")) || !bytes.Contains(data, []byte(operation)) {
		t.Fatalf("login definition lacks recovery identity: %v", err)
	}
	if runtime.GOOS == "darwin" {
		validate := exec.Command("/usr/bin/plutil", "-lint", "--", path)
		validate.Dir = filepath.Dir(path)
		if err = validate.Run(); err != nil {
			t.Fatalf("native plist rejected: %v", err)
		}
	}
}

func TestGraphicalRecoveryWantsOnlyTheExactPrivateUnit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	j, err := recovery("linux", operation, "/directory with % and $")
	if err != nil {
		t.Fatal(err)
	}
	if err = j.update(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(j.directory, j.wants, j.name)
	unit, err := os.ReadFile(link)
	if err != nil || !strings.Contains(string(unit), `ExecStart="/directory with %% and $$/delegate" upgrade --recover-login `+operation) || !strings.Contains(string(unit), "PartOf=graphical-session.target") {
		t.Fatalf("invalid systemd recovery command: %v", err)
	}
	if err = j.update(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(link); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("temporary wants link remained")
	}
}

func TestRefusesChangedOrLinkedRecoveryJob(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	j, err := recovery("darwin", operation, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(j.directory, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(j.directory, j.name)
	victim := filepath.Join(t.TempDir(), "other.plist")
	if err = os.WriteFile(victim, j.data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(victim, path); err != nil {
		t.Fatal(err)
	}
	for _, arm := range []bool{true, false} {
		if err = j.update(t.Context(), arm); !errors.Is(err, ErrConflict) {
			t.Fatalf("adopted symlink: %v", err)
		}
	}
	got, err := os.Readlink(path)
	if err != nil || got != victim {
		t.Fatalf("unrelated job changed: %v", err)
	}
}

func TestRecoveryUsesOneLoginAcrossManualHosts(t *testing.T) {
	active := "2:100"
	var lookupErr error
	current := func(context.Context, string) (string, error) { return active, lookupErr }
	var owners []string
	submit := func(_ context.Context, _ string, argv []string) error {
		if len(argv) < 6 || argv[1] != "upgrade" || argv[2] != "--session-host" || argv[4] != "--" {
			t.Fatalf("unbound launch: %q", argv)
		}
		owners = append(owners, argv[3])
		return nil
	}
	exe := filepath.Join(t.TempDir(), "delegate")
	start := hosts(operation, "linux", current, submit)
	if err := start(t.Context(), exe, []string{"scheduler", "serve"}); err != nil {
		t.Fatal(err)
	}
	// The original login remains online while a second seat becomes active.
	active = "3:200"
	if err := start(t.Context(), exe, []string{"gateway", "serve"}); err != nil {
		t.Fatal(err)
	}
	// A new invocation must reselect even when recovering the same operation.
	next := hosts(operation, "linux", current, submit)
	if err := next(t.Context(), exe, []string{"scheduler", "serve"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(owners, []string{"2:100", "2:100", "3:200"}) {
		t.Errorf("incorrect manual host login bindings: %q", owners)
	}

	ambiguous := errors.New("two active logins")
	lookupErr = ambiguous
	blocked := hosts(operation, "linux", current, submit)
	for _, service := range []string{"scheduler", "gateway"} {
		if err := blocked(t.Context(), exe, []string{service, "serve"}); !errors.Is(err, ambiguous) {
			t.Errorf("lost login ambiguity on %s: %v", service, err)
		}
		lookupErr = nil
	}
	if len(owners) != 3 {
		t.Errorf("ambiguous recovery started a host: %q", owners)
	}
}
