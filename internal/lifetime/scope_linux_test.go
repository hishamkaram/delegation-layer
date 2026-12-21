//go:build linux

package lifetime

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"

	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/cgroupref"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func TestCgroupEmptyDoesNotTreatReadErrorsAsEmpty(t *testing.T) {
	empty, err := cgroupEmpty("/definitely/missing/delegation-layer-cgroup")
	if empty || err == nil {
		t.Fatalf("cgroupEmpty = (%t, %v), want false/non-nil", empty, err)
	}
}

func TestOpenRejectsMalformedCgroupReferences(t *testing.T) {
	for _, identifier := range []string{
		"cgroup2:not-base64:1:2",
		"cgroup2:Ly90bXAvLi4=:1:2",
		"cgroup2:Ly90bXA=:not-a-number:2",
	} {
		ref, err := NewRef(lifetimebackend.KindCgroupV2, lifetimebackend.AssuranceExact, identifier)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Open(ref); !errors.Is(err, scopeerr.ErrInvalidRef) {
			t.Fatalf("Open(%q) error = %v, want ErrInvalidRef", identifier, err)
		}
	}
}

func TestLinuxCgroupOpenChecksIdentityAndConfigureConflicts(t *testing.T) {
	plan, err := Prepare("open-root", "task", "open-task")
	if err != nil {
		t.Fatal(err)
	}
	scope, err := CreatePrepared(plan)
	if err != nil {
		t.Fatal(err)
	}
	ref := scope.Reference()
	if ref.Kind() != lifetimebackend.KindCgroupV2 {
		if releaseErr := scope.Release(); releaseErr != nil {
			t.Logf("fallback scope cleanup: %v", releaseErr)
		}
		t.Skipf("cgroup v2 delegation unavailable; selected %s", ref.Kind())
	}
	t.Cleanup(func() { cleanupLinuxScopeAfterDestroy(t, scope, "created cgroup") })

	reopened, err := Open(ref)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupLinuxScopeAfterDestroy(t, reopened, "reopened cgroup") })

	path, dev, ino, err := cgroupref.Decode(ref.Identifier())
	if err != nil {
		t.Fatal(err)
	}
	wrongIdentity, err := NewRef(lifetimebackend.KindCgroupV2, lifetimebackend.AssuranceExact, cgroupref.Encode(path, dev, ino+1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(wrongIdentity); !errors.Is(err, scopeerr.ErrInvalidRef) {
		t.Fatalf("Open wrong cgroup identity error = %v, want ErrInvalidRef", err)
	}

	cmd := exec.Command("sleep", "1")
	cmd.Dir = t.TempDir()
	attr := &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: 1234}
	cmd.SysProcAttr = attr
	if err := reopened.Configure(cmd); !errors.Is(err, scopeerr.ErrConflictingSysProc) {
		t.Fatalf("cgroup Configure error = %v, want ErrConflictingSysProc", err)
	}
	if cmd.SysProcAttr != attr || attr.CgroupFD != 1234 {
		t.Fatalf("cgroup Configure changed conflicting SysProcAttr: %#v", cmd.SysProcAttr)
	}

	if err := scope.DestroyEmpty(); err != nil {
		t.Fatal(err)
	}
	if err := scope.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxCgroupOpenReportsAbsentRecordedScope(t *testing.T) {
	plan, err := Prepare("absent-root", "task", "absent-task")
	if err != nil {
		t.Fatal(err)
	}
	scope, err := CreatePrepared(plan)
	if err != nil {
		t.Fatal(err)
	}
	ref := scope.Reference()
	if ref.Kind() != lifetimebackend.KindCgroupV2 {
		if releaseErr := scope.Release(); releaseErr != nil {
			t.Logf("fallback scope cleanup: %v", releaseErr)
		}
		t.Skipf("cgroup v2 delegation unavailable; selected %s", ref.Kind())
	}
	t.Cleanup(func() { cleanupLinuxScopeAfterDestroy(t, scope, "removed cgroup") })

	path, _, _, err := cgroupref.Decode(ref.Identifier())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := scope.DestroyEmpty(); err != nil {
		t.Fatalf("DestroyEmpty after external removal: %v", err)
	}
	if err := scope.Release(); err != nil {
		t.Fatalf("Release after external removal: %v", err)
	}
	if err := scope.DestroyEmpty(); err != nil {
		t.Fatalf("repeated DestroyEmpty after external removal: %v", err)
	}
	if _, err := Open(ref); !errors.Is(err, scopeerr.ErrScopeAbsent) {
		t.Fatalf("Open removed cgroup error = %v, want ErrScopeAbsent", err)
	}
}

func cleanupLinuxScopeAfterDestroy(t *testing.T, scope *Scope, label string) {
	t.Helper()
	if err := scope.DestroyEmpty(); err != nil {
		t.Errorf("%s DestroyEmpty: %v", label, err)
		return
	}
	if err := scope.Release(); err != nil {
		t.Errorf("%s Release: %v", label, err)
	}
}
