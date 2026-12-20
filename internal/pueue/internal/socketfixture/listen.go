package socketfixture

import (
	"errors"
	"net"
	"os"
	"strings"
	"testing"
)

func Refused(t *testing.T, path string) os.FileInfo {
	t.Helper()
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	unixListener, ok := listener.(*net.UnixListener)
	if !ok {
		t.Fatalf("listener type = %T, want *net.UnixListener", listener)
	}
	unixListener.SetUnlinkOnClose(false)
	if err = listener.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			t.Error(removeErr)
		}
	})
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func Listen(t *testing.T, endpoint string) net.Listener {
	t.Helper()
	const prefix = "unix:"
	if !strings.HasPrefix(endpoint, prefix) {
		t.Fatalf("private supervisor endpoint = %q, want Unix socket", endpoint)
	}
	listener, err := net.Listen("unix", strings.TrimPrefix(endpoint, prefix))
	if err != nil {
		t.Fatal(err)
	}
	return listener
}
