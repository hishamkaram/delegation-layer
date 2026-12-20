package generationfixture

import (
	"os"
	"testing"
)

// FailPrivateSupervisorBarrier fails the private directory barrier natively.
// The barrier opens base for reading, so an unreadable directory fails it
// while record reads, which need only search permission, still succeed.
func FailPrivateSupervisorBarrier(t *testing.T, base string) (restore func()) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("a superuser opens an unreadable directory, so its barrier cannot be failed natively")
	}
	info, err := os.Stat(base)
	if err != nil {
		t.Fatal(err)
	}
	restore = func() {
		if chmodErr := os.Chmod(base, info.Mode().Perm()); chmodErr != nil {
			t.Errorf("restore private supervisor directory permissions: %v", chmodErr)
		}
	}
	t.Cleanup(restore)
	if err = os.Chmod(base, 0o300); err != nil {
		t.Fatal(err)
	}
	return restore
}
