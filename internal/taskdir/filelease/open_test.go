package filelease

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/lockcontention"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"

	"golang.org/x/sys/unix"
)

func TestInterruptedWaitPreservesBothCausesAndRejectsIndependentFaults(t *testing.T) {
	lock, err := OpenLockFile(filepath.Join(t.TempDir(), "maintenance.lock"), LockLevelMaintenance)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, lock.Close()) })
	testassert.Must(t, lock.LockEX(t.Context()))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	expired, stop := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer stop()
	busy := lock.LockSHNonblocking()
	wait := lock.LockSH(ctx)
	if !lockcontention.Only(busy) || lockcontention.Only(wait) || !errors.Is(wait, task.ErrLockBusy) || !errors.Is(wait, context.Canceled) ||
		wait.Error() != fmt.Sprintf("%v: %v", task.ErrLockBusy, context.Canceled) {
		t.Fatalf("changed waiting or nonblocking errors: wait=%v busy=%v", wait, busy)
	}
	if !InterruptedWait(ctx, wait) || !InterruptedWait(expired, lock.LockSH(expired)) || InterruptedWait(t.Context(), wait) || InterruptedWait(expired, wait) {
		t.Fatalf("caller cancellation vs independent timeout: %v", wait)
	}
	for _, other := range []error{
		busy, errors.Join(task.ErrLockBusy, ctx.Err()), errors.Join(wait, os.ErrPermission),
		errors.Join(wait, ctx.Err()), errors.Join(wait, prooferr.ErrUncertainDurability), errors.Join(wait, task.ErrStageCleanup),
	} {
		if InterruptedWait(ctx, other) {
			t.Errorf("misclassified a distinct cause: %v", other)
		}
	}
}

// cancelOnceExists reports cancellation only after path exists, so it is live
// while the lock's parent is prepared and done once that preparation finishes.
type cancelOnceExists struct {
	context.Context
	path string
}

func (c cancelOnceExists) Err() error {
	if _, err := os.Lstat(c.path); err == nil {
		return context.Canceled
	}
	return nil
}

func requireAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s exists after a refused open: %v", path, err)
	}
}

func TestOpenLockFileContextRefusesDoneContextsBeforeCreatingAnything(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer cancelExpired()
	var absent context.Context
	cases := map[string]struct {
		ctx  context.Context
		want error
	}{
		"nil":      {ctx: absent, want: context.Canceled},
		"canceled": {ctx: canceled, want: context.Canceled},
		"expired":  {ctx: expired, want: context.DeadlineExceeded},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			missing := filepath.Join(base, "missing")
			lock, err := OpenLockFileContext(tc.ctx, filepath.Join(missing, "nested", "owner.lock"), LockLevelNone)
			if !errors.Is(err, tc.want) || lock != nil {
				t.Fatalf("open = %v, %v; want %v", lock, err, tc.want)
			}
			requireAbsent(t, missing)
			existing, err := OpenLockFileContext(tc.ctx, filepath.Join(base, "owner.lock"), LockLevelNone)
			if !errors.Is(err, tc.want) || existing != nil {
				t.Fatalf("open beside an existing parent = %v, %v; want %v", existing, err, tc.want)
			}
			requireAbsent(t, filepath.Join(base, "owner.lock"))
		})
	}
}

func TestOpenLockFileContextChecksCancellationBeforeTheInodeOpen(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "scheduler")
	path := filepath.Join(parent, "owner.lock")
	ctx := cancelOnceExists{Context: context.Background(), path: parent}
	lock, err := OpenLockFileContext(ctx, path, LockLevelNone)
	if !errors.Is(err, context.Canceled) || lock != nil {
		t.Fatalf("open = %v, %v; want context.Canceled after parent preparation", lock, err)
	}
	info, err := os.Lstat(parent)
	if err != nil || info.Mode() != os.ModeDir|0o700 {
		t.Fatalf("prepared parent %v, %v; want a private directory", info, err)
	}
	requireAbsent(t, path)
}

func TestOpenLockFileContextCreatesAndReopensOneInode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "owner.lock")
	first, err := OpenLockFileContext(context.Background(), path, LockLevelNone)
	if err != nil {
		t.Fatal(err)
	}
	inode := first.Inode()
	if err = first.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode() != 0o600 {
		t.Fatalf("lock file %v, %v; want mode 0600", info, err)
	}
	reopened, err := OpenLockFileContext(context.Background(), path, LockLevelNone)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { testassert.Must(t, reopened.Close()) }()
	wrapped, err := OpenLockFile(path, LockLevelNone)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { testassert.Must(t, wrapped.Close()) }()
	if reopened.Inode() != inode || wrapped.Inode() != inode {
		t.Fatalf("inodes %d and %d, want the created %d", reopened.Inode(), wrapped.Inode(), inode)
	}
}

func TestOpenLockFileContextOpensAnExistingExclusiveCreateWinner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "owner.lock")
	winner, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	var stat unix.Stat_t
	if err = errors.Join(unix.Fstat(int(winner.Fd()), &stat), winner.Close()); err != nil {
		t.Fatal(err)
	}
	lock, err := OpenLockFileContext(context.Background(), path, LockLevelNone)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { testassert.Must(t, lock.Close()) }()
	if lock.Inode() != uint64(stat.Ino) {
		t.Fatalf("lock inode %d is not the existing winner %d", lock.Inode(), stat.Ino)
	}
}

func TestOpenLockFileContextKeepsParentRefusals(t *testing.T) {
	base := t.TempDir()
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(base, "shared.lock")
	if err := os.WriteFile(shared, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(file, "owner.lock"), filepath.Join(link, "owner.lock"), shared} {
		lock, err := OpenLockFileContext(context.Background(), path, LockLevelNone)
		_, wrapperErr := OpenLockFile(path, LockLevelNone)
		if err == nil || lock != nil || wrapperErr == nil || err.Error() != wrapperErr.Error() {
			t.Errorf("%s: context open %v, %v; wrapper %v; want the same refusal", path, lock, err, wrapperErr)
		}
	}
	requireAbsent(t, filepath.Join(target, "owner.lock"))
}

type lockOpenCase struct {
	name   string
	create bool
	errors []error
	flags  []int
	want   error
}

func TestOpenLockInodeUsesExclusiveCreationAndExistingWinner(t *testing.T) {
	createFlags := unix.O_CREAT | unix.O_EXCL | unix.O_RDWR
	for _, tc := range []lockOpenCase{
		{"created", true, []error{nil}, []int{createFlags}, nil},
		{"existing winner", true, []error{fmt.Errorf("create: %w", os.ErrExist), nil}, []int{createFlags, unix.O_RDWR}, nil},
		{"creation denied", true, []error{os.ErrPermission}, []int{createFlags}, os.ErrPermission},
		{"creation parent missing", true, []error{os.ErrNotExist}, []int{createFlags}, os.ErrNotExist},
		{"winner disappeared", true, []error{os.ErrExist, os.ErrNotExist}, []int{createFlags, unix.O_RDWR}, os.ErrNotExist},
		{"reopened", false, []error{nil}, []int{unix.O_RDWR}, nil},
		{"missing existing lock", false, []error{os.ErrNotExist}, []int{unix.O_RDWR}, os.ErrNotExist},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkLockOpenCase(t, tc)
		})
	}
}

func checkLockOpenCase(t *testing.T, tc lockOpenCase) {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "lock")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	var calls []int
	opened, err := openLockInode(func(flags int) (*os.File, error) {
		calls = append(calls, flags)
		if len(calls) > len(tc.errors) {
			t.Error("unexpected extra open attempt")
			return nil, os.ErrInvalid
		}
		if openErr := tc.errors[len(calls)-1]; openErr != nil {
			return nil, openErr
		}
		return file, nil
	}, tc.create)
	if !errors.Is(err, tc.want) || !slices.Equal(calls, tc.flags) {
		t.Fatalf("opens=%v error=%v; want opens=%v error=%v", calls, err, tc.flags, tc.want)
	}
	if tc.want == nil && opened != file || tc.want != nil && opened != nil {
		t.Fatal("open result did not preserve the selected file or failure")
	}
}

func TestRootedRefusalKeepsDescriptorFailure(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "lock")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, statErr := f.Stat(); !errors.Is(statErr, os.ErrClosed) {
			t.Errorf("leaked descriptor: %v", f.Close())
		}
	})
	refusal := errors.New("observer refused lock")
	lock, err := OpenExistingRooted(f.Name(), LockLevelNone, Rooted{
		Open: func(int) (*os.File, error) { return f, nil },
		Observe: func(string) error {
			// Consume the descriptor at the observation gate to force an independent close fault.
			if closeErr := f.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
			return refusal
		},
	})
	if lock != nil || !errors.Is(err, refusal) || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("lost refusal or descriptor failure: %v, %v", lock, err)
	}
}

func TestRootedCollisionRequiresCleanParentClose(t *testing.T) {
	fault := errors.New("parent close failed")
	calls := 0
	lock, err := OpenRooted("lock", LockLevelNone, Rooted{
		Open: func(int) (*os.File, error) {
			calls++
			return nil, errors.Join(unix.EEXIST, fault)
		},
	}, nil)
	if lock != nil || calls != 1 || !errors.Is(err, os.ErrExist) || !errors.Is(err, fault) {
		t.Fatalf("collision retried or dropped cause: calls=%d lock=%v err=%v", calls, lock, err)
	}
}
