package recordfile_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"golang.org/x/sys/unix"
)

func TestOpenRegularRefusesRacedPipeAndFinalSymlink(t *testing.T) {
	base := t.TempDir()
	fifo := filepath.Join(base, "config.fifo")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() {
		_, err := recordfile.Read(fifo, protocol.MaxControlBytes)
		finished <- err
	}()
	select {
	case err := <-finished:
		if !errors.Is(err, protocol.ErrConfiguration) {
			t.Fatalf("FIFO refusal lost configuration error: %v", err)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("FIFO read blocked instead of refusing")
	}
	target := filepath.Join(base, "target")
	if err := os.WriteFile(target, []byte("config"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := recordfile.Read(link, protocol.MaxControlBytes); !errors.Is(err, protocol.ErrConfiguration) {
		t.Fatalf("final symlink was followed: %v", err)
	}
}
