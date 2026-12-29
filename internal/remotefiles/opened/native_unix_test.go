//go:build linux || darwin

package opened

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/fixture"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/transferfault"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestReadOpenDoesNotBlockOnConcurrentFIFOReplacement(t *testing.T) {
	root := fixture.Root(t)
	fixture.Write(t, root, "selected", "regular")
	before, err := root.Lstat("selected")
	if err != nil {
		t.Fatal(err)
	}
	if err = root.Remove("selected"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root.Name(), "selected")
	if err = syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := boundedFIFOOpen(t, path, func() (*os.File, error) {
		return openReadOnly(root, "selected")
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	after, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	var invalid *transferfault.SourceValidityError
	if err = validateOpenedRegular("selected", before, after, 1); !errors.As(err, &invalid) || invalid.Reason() != "changed" {
		t.Fatalf("replacement descriptor was accepted: %v", err)
	}
}

func TestWritableOpenRefusesFIFOReplacementWithoutWaitingForReader(t *testing.T) {
	root := fixture.Root(t)
	fixture.Write(t, root, "selected", "regular")
	path := filepath.Join(root.Name(), "selected")
	file, err := boundedFIFOOpen(t, path, func() (*os.File, error) {
		return openRegular(root, "selected", nil, nil, func(r *os.Root, name string) (*os.File, error) {
			if removeErr := r.Remove(name); removeErr != nil {
				return nil, removeErr
			}
			if fifoErr := syscall.Mkfifo(path, 0o600); fifoErr != nil {
				return nil, fifoErr
			}
			return openWriteOnly(r, name)
		})
	})
	if file != nil {
		t.Fatalf("writable FIFO returned: %v", errors.Join(err, file.Close()))
	}
	if !errors.Is(err, syscall.ENXIO) {
		t.Fatalf("write-only FIFO without a reader returned %v, want ENXIO", err)
	}
}

func boundedFIFOOpen(t *testing.T, path string, open func() (*os.File, error)) (*os.File, error) {
	t.Helper()
	type result struct {
		file *os.File
		err  error
	}
	opened := make(chan result, 1)
	go func() { file, openErr := open(); opened <- result{file, openErr} }()
	var observed result
	select {
	case observed = <-opened:
	case <-time.After(hanglimit.Duration):
		// Release a defective blocking open before failing; the test owns this FIFO.
		peer, openErr := syscall.Open(path, syscall.O_RDWR|syscall.O_NONBLOCK, 0)
		if openErr != nil {
			t.Fatalf("release blocked FIFO open: %v", openErr)
		}
		observed = <-opened
		closeErr := syscall.Close(peer)
		if observed.file != nil {
			closeErr = errors.Join(closeErr, observed.file.Close())
		}
		t.Fatalf("native open blocked on FIFO replacement (cleanup=%v)", closeErr)
	}
	return observed.file, observed.err
}

func TestWritableOpenRefusesSymlinkEvenToOriginalInode(t *testing.T) {
	root := fixture.Root(t)
	fixture.Write(t, root, "selected", "regular")
	file, err := openRegular(root, "selected", nil, nil, func(r *os.Root, name string) (*os.File, error) {
		if renameErr := r.Rename(name, "moved"); renameErr != nil {
			t.Fatal(renameErr)
		}
		if linkErr := r.Symlink("moved", name); linkErr != nil {
			t.Fatal(linkErr)
		}
		return openWriteOnly(r, name)
	})
	if file != nil {
		t.Fatalf("writable descriptor through substituted symlink: %v", errors.Join(err, file.Close()))
	}
	var invalid *transferfault.SourceValidityError
	if !errors.As(err, &invalid) || invalid.Reason() != "changed" {
		t.Fatalf("symlink replacement error = %v", err)
	}
}

func TestOpenedRegularRechecksSameInodeLinkCount(t *testing.T) {
	root := fixture.Root(t)
	fixture.Write(t, root, "selected", "regular")
	before, err := root.Lstat("selected")
	if err != nil {
		t.Fatal(err)
	}
	if err = root.Link("selected", "added-link"); err != nil {
		t.Fatal(err)
	}
	file, err := openReadOnly(root, "selected")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	after, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Fatal("test did not preserve native file identity")
	}
	var invalid *transferfault.SourceValidityError
	if err = validateOpenedRegular("selected", before, after, 1); !errors.As(err, &invalid) || invalid.Reason() != "hard_link" {
		t.Fatalf("new hard link was accepted: %v", err)
	}
}
