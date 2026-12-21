package filelease

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"golang.org/x/sys/unix"
)

func openTestDirectoryLock(t *testing.T, path string) *LockFile {
	t.Helper()
	lock, err := OpenDirectoryLock(path, LockLevelRun)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, lock.Close()) })
	return lock
}

func TestDirectoryLockPreservesSharedResourcePermissions(t *testing.T) {
	path := t.TempDir()
	testassert.Must(t, os.Chmod(path, 0o755))
	lock := openTestDirectoryLock(t, path)
	testassert.Must(t, lock.LockEX(t.Context()))
	info, err := os.Stat(path)
	testassert.Must(t, err)
	entries, err := os.ReadDir(path)
	testassert.Must(t, err)
	if info.Mode().Perm() != 0o755 || len(entries) != 0 {
		t.Fatal("directory locking changed shared permissions or created metadata")
	}
}

func TestExclusiveFileTransferConsumesOriginalOwner(t *testing.T) {
	path := t.TempDir()
	lock := openTestDirectoryLock(t, path)
	testassert.Must(t, lock.LockEX(t.Context()))
	file, err := lock.TakeExclusiveFile()
	testassert.Must(t, err)
	t.Cleanup(func() {
		if file != nil {
			testassert.Must(t, file.Close())
		}
	})
	testassert.Must(t, lock.Unlock())
	testassert.Must(t, lock.Close())
	if lock.Fd() != -1 {
		t.Fatal("transferred owner retained a reusable descriptor number")
	}
	if _, err = lock.TakeExclusiveFile(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("second transfer = %v, want closed owner", err)
	}
	contender := openTestDirectoryLock(t, path)
	if err = contender.LockEXNonblocking(); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("original owner unlocked its transferred lease: %v", err)
	}
	testassert.Must(t, file.Close())
	file = nil
	testassert.Must(t, contender.LockEX(t.Context()))
}

func TestExclusiveFileTransferRejectsUnheldAndSharedLocks(t *testing.T) {
	path := t.TempDir()
	lock := openTestDirectoryLock(t, path)
	if _, err := lock.TakeExclusiveFile(); !errors.Is(err, ErrLockNotHeld) {
		t.Fatalf("unheld transfer = %v", err)
	}
	testassert.Must(t, lock.LockSH(t.Context()))
	if _, err := lock.TakeExclusiveFile(); !errors.Is(err, ErrLockNotHeld) {
		t.Fatalf("shared transfer = %v", err)
	}
	contender := openTestDirectoryLock(t, path)
	if err := contender.LockEXNonblocking(); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("failed transfer consumed its shared lease: %v", err)
	}
	testassert.Must(t, lock.Unlock())
	testassert.Must(t, contender.LockEX(t.Context()))
}

func TestExclusiveFileTransferRejectsChangedDirectoryIdentity(t *testing.T) {
	parent := t.TempDir()
	path := filepath.Join(parent, "common")
	testassert.Must(t, os.Mkdir(path, 0o755))
	lock := openTestDirectoryLock(t, path)
	testassert.Must(t, lock.LockEX(t.Context()))
	testassert.Must(t, os.Rename(path, filepath.Join(parent, "retained")))
	testassert.Must(t, os.Mkdir(path, 0o755))
	if _, err := lock.TakeExclusiveFile(); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("transfer accepted a replaced directory: %v", err)
	}
}

func TestDirectoryLockRejectsFilesAndSymlinks(t *testing.T) {
	parent := t.TempDir()
	file := filepath.Join(parent, "file")
	link := filepath.Join(parent, "link")
	testassert.Must(t, os.WriteFile(file, nil, 0o600))
	testassert.Must(t, os.Symlink(parent, link))
	for _, path := range []string{file, link} {
		lock, err := OpenDirectoryLock(path, LockLevelRun)
		if err == nil {
			testassert.Must(t, lock.Close())
			t.Fatalf("directory lock accepted %s", path)
		}
	}
}

func TestLockFileOrderingAndCloexec(t *testing.T) {
	tmpDir := t.TempDir()
	lockPath := filepath.Join(tmpDir, ".test.lock")

	l1, openErr := OpenLockFile(lockPath, LockLevelAdmission)
	if openErr != nil {
		t.Fatalf("OpenLockFile failed: %v", openErr)
	}
	defer func() { testassert.Must(t, l1.Close()) }()

	// Verify FD_CLOEXEC
	flags, fcntlErr := unix.FcntlInt(uintptr(l1.Fd()), unix.F_GETFD, 0)
	if fcntlErr != nil {
		t.Fatal(fcntlErr)
	}
	if flags&unix.FD_CLOEXEC == 0 {
		t.Errorf("expected FD_CLOEXEC set on lock fd")
	}

	// Shared lock
	if shErr := l1.LockSH(context.Background()); shErr != nil {
		t.Fatalf("LockSH failed: %v", shErr)
	}

	// Open second handle on same lock file
	l2, l2Err := OpenLockFile(lockPath, LockLevelAdmission)
	if l2Err != nil {
		t.Fatalf("OpenLockFile l2 failed: %v", l2Err)
	}
	defer func() { testassert.Must(t, l2.Close()) }()

	// Inode must be identical
	if l1.Inode() != l2.Inode() {
		t.Errorf("expected stable inode across lock opens: %d vs %d", l1.Inode(), l2.Inode())
	}

	// Another SH lock succeeds concurrently
	if concErr := l2.LockSH(context.Background()); concErr != nil {
		t.Fatalf("concurrent LockSH failed: %v", concErr)
	}

	// EX lock from l2 must fail with ErrLockBusy while l1 holds SH
	if unErr := l2.Unlock(); unErr != nil {
		t.Fatal(unErr)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if exErr := l2.LockEX(ctx); !errors.Is(exErr, task.ErrLockBusy) {
		t.Errorf("expected ErrLockBusy for LockEX while SH held, got: %v", exErr)
	}

	// Release l1, now l2 EX succeeds
	if un1Err := l1.Unlock(); un1Err != nil {
		t.Fatal(un1Err)
	}
	if exSuccErr := l2.LockEX(context.Background()); exSuccErr != nil {
		t.Fatalf("LockEX after unlock failed: %v", exSuccErr)
	}
}
