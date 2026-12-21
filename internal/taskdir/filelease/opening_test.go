package filelease

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestPublicationConsumesPrivateCloseAuthority(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scratch")
	open := func(name string, flags int) (*os.File, error) { return os.OpenFile(name, flags, 0o600) }
	opening, err := OpenExclusiveProbe(path, open, func() LockFaultInjector { return nil })
	testassert.Must(t, err)
	copyOfOpening := *opening
	lock := opening.Borrow()
	t.Cleanup(func() { testassert.Must(t, lock.Close()) })
	testassert.Must(t, lock.LockEXNonblocking())
	if _, err = opening.Publish(); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("active lease transferred: %v", err)
	}
	if f, dupErr := lock.DuplicateHeldFile("copy"); f != nil || !errors.Is(dupErr, task.ErrInvalidPermit) {
		if f != nil {
			testassert.Must(t, f.Close())
		}
		t.Fatalf("private lock duplicated: %v", dupErr)
	}
	if f, takeErr := lock.TakeExclusiveFile(); f != nil || !errors.Is(takeErr, task.ErrInvalidPermit) {
		if f != nil {
			testassert.Must(t, f.Close())
		}
		t.Fatalf("private lock transferred: %v", takeErr)
	}
	testassert.Must(t, lock.Unlock())
	published, err := opening.Publish()
	testassert.Must(t, err)
	testassert.Must(t, published.LockSHNonblocking())
	if err = copyOfOpening.Discard(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("private teardown remained usable: %v", err)
	}
	other, err := OpenLockFile(path, LockLevelNone)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, other.Close()) })
	if err = other.LockEXNonblocking(); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("lost published lease: %v", err)
	}
	testassert.Must(t, published.Unlock())
	testassert.Must(t, other.LockEXNonblocking())
}
