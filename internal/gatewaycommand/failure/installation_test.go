package failure_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/failure"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
)

func TestServiceStartDistinguishesPauseFromInvalidInstallation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, "tasks")
	if err := selectedprofile.CheckStart(root); err != nil {
		t.Fatal(err)
	}
	err := activation.WithLease(t.Context(), func(l *activation.Lease) error {
		s := l.Snapshot()
		s.Change = &activation.Change{Operation: "upgrade-v1:" + strings.Repeat("a", 32), Phase: activation.Preparing, Roots: []string{root}, Installation: activation.Installation{Channel: "shell", Bin: filepath.Join(home, "bin")}, Target: filepath.Join(home, "next"), Plan: []byte("{}")}
		return l.Save(s)
	})
	if err != nil {
		t.Fatal(err)
	}
	check := func(reason, action string, want int) {
		t.Helper()
		got, next, code := failure.Project(selectedprofile.CheckStart(root))
		if code != want || got != reason || next != action {
			t.Errorf("want %s, got %d %s %s", reason, code, got, next)
		}
	}
	check("installation_upgrade_pending", "inspect_upgrade_status", 3)
	dir, err := activation.Directory()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "activation.json"), []byte("private-invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("installation_state_invalid", "stop_and_report", 1)
}

func TestProfileRegistrationExplainsInstallationLockFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, "tasks")
	err := activation.WithLease(t.Context(), func(l *activation.Lease) error {
		s := l.Snapshot()
		s.Bindings = []activation.Binding{{Root: root, Installation: activation.Installation{Channel: "shell", Bin: filepath.Join(home, "bin")}}}
		return l.Save(s)
	})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := activation.Directory()
	if err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(dir, "upgrade.lock")
	if err = os.Rename(lock, lock+".saved"); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	err = activation.RegisterProfile(t.Context(), root, filepath.Join(home, "another-profile"))
	got, next, exit := failure.Project(err)
	if exit != 1 || got != "installation_lock_unavailable" || next != "stop_and_report" {
		t.Fatalf("registration lock fault was misreported: %s %s %d (%v)", got, next, exit, err)
	}
}

func TestInstallationWriteAndCloseFailuresAreNotPending(t *testing.T) {
	for _, tc := range []struct {
		fault error
		want  string
	}{
		{diagnostic.StateSave.Wrap(os.ErrPermission), "installation_save_unconfirmed"},
		{errors.Join(activation.ErrConflict, diagnostic.LockClose.Wrap(os.ErrInvalid)), "installation_lock_close_failed"},
	} {
		got, next, exit := failure.Project(tc.fault)
		if exit != 1 || got != tc.want || next != "stop_and_report" {
			t.Errorf("wanted fault %s, got %s %s %d", tc.want, got, next, exit)
		}
	}
}
