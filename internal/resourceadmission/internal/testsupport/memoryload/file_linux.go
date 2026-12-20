//go:build linux

package memoryload

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"testing"
)

const (
	pageBytes             = 4096
	fixtureWriteChunkSize = 1 << 20
)

// Load owns every file and allocation the test creates.
type Load struct {
	t    *testing.T
	anon []byte
	dirs []string
}

func New(t *testing.T) *Load {
	f := &Load{t: t}
	t.Cleanup(f.release)
	return f
}

func (f *Load) release() {
	f.anon = nil
	for _, dir := range f.dirs {
		if err := os.RemoveAll(dir); err != nil {
			f.t.Errorf("remove fixture %s: %v", dir, err)
		}
	}
	debug.FreeOSMemory()
}

// File writes size bytes of non-zero data under parent. A synced file leaves
// clean cache; an unsynced one leaves dirty pages until writeback.
func (f *Load) File(parent, name string, size int, sync bool) {
	f.t.Helper()
	dir, err := os.MkdirTemp(parent, "ra-native-")
	if err != nil {
		f.t.Fatalf("fixture directory under %q: %v", parent, err)
	}
	f.dirs = append(f.dirs, dir)
	out, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		f.t.Fatalf("create fixture: %v", err)
	}
	chunk := make([]byte, fixtureWriteChunkSize)
	for i := range chunk {
		chunk[i] = byte(i%251 + 1)
	}
	for written := 0; written < size; written += len(chunk) {
		if _, err = out.Write(chunk); err != nil {
			f.t.Fatalf("write fixture: %v", errors.Join(err, out.Close()))
		}
	}
	if sync {
		if err = out.Sync(); err != nil {
			f.t.Fatalf("sync fixture: %v", errors.Join(err, out.Close()))
		}
	}
	if err = out.Close(); err != nil {
		f.t.Fatalf("close fixture: %v", err)
	}
}

func (f *Load) Allocate(size int) {
	f.anon = make([]byte, size)
	for i := 0; i < len(f.anon); i += pageBytes {
		f.anon[i] = 1
	}
	runtime.KeepAlive(f.anon)
}
