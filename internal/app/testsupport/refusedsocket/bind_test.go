package refusedsocket

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	supervisorpaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
)

func TestRefusedAppSocketStaysRefusedWithRetainedDescriptor(t *testing.T) {
	t.Parallel()
	path := filepath.Join(supervisorpaths.CanonicalTempDir(t), "refused.sock")
	socket := Bind(t, path)
	before, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if before.Mode()&os.ModeSocket == 0 {
		t.Fatal("refused endpoint is not a native socket")
	}
	syscall.ForkLock.RLock()
	descriptor, err := syscall.Dup(int(socket.Fd()))
	if err == nil {
		syscall.CloseOnExec(descriptor)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	duplicate := os.NewFile(uintptr(descriptor), "retained-refused-endpoint")
	t.Cleanup(func() {
		if closeErr := duplicate.Close(); closeErr != nil && !errors.Is(closeErr, os.ErrClosed) {
			t.Error(closeErr)
		}
	})
	if err = socket.Close(); err != nil {
		t.Fatal(err)
	}
	dialer := net.Dialer{Timeout: 10 * time.Second}
	connection, dialErr := dialer.DialContext(t.Context(), "unix", path)
	if connection != nil {
		if closeErr := connection.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("refusal observation changed socket inode: info=%v err=%v", after, err)
	}
	if !errors.Is(dialErr, syscall.ECONNREFUSED) {
		t.Fatalf("socket with retained descriptor is not a proven refusal: %v", dialErr)
	}
}
