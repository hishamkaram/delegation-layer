package callerfixture

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/relay"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/relayfixture"
)

// Launcher records launchctl decisions; OnSubmit plays the launchd job.
type Launcher struct {
	mu           sync.Mutex
	AvailableErr error
	SubmitErr    error
	RemoveErr    error
	Submitted    []string
	Removed      []string
	OnSubmit     func(requestDir string)
}

func (f *Launcher) Available(context.Context) error { return f.AvailableErr }

func (f *Launcher) Submit(_ context.Context, label, plistPath string) error {
	f.mu.Lock()
	f.Submitted = append(f.Submitted, label)
	f.mu.Unlock()
	if f.OnSubmit != nil {
		f.OnSubmit(filepath.Dir(plistPath))
	}
	return f.SubmitErr
}

func (f *Launcher) Remove(_ context.Context, label string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Removed = append(f.Removed, label)
	return f.RemoveErr
}

type Fixture struct {
	Root   string
	Params guisession.Params
	Env    []string
}

func New(t *testing.T, launcher guisession.Launcher) Fixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=/Users/x", "TOKEN=caf\xe9"}
	return Fixture{Root: root, Env: env, Params: guisession.Params{
		Root: root, RootID: relayfixture.RootID, UID: os.Getuid(), Context: relayfixture.Context(),
		Deadline: time.Now().Add(10 * time.Second), Environment: env,
		Runner: "/usr/local/bin/delegate-run", Launcher: launcher,
		Report: func(err error) { t.Errorf("cleanup reported %v", err) },
	}}
}

func (f Fixture) RequireAreaEmpty(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(f.Root, relay.AreaName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("relay area retains %v", entries)
	}
}

func WriteClaim(t *testing.T, dir string, self processidentity.ProcessRef) {
	t.Helper()
	bootID, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	handle, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := handle.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if err = relay.WriteClaim(handle, bootID, self); err != nil {
		t.Fatal(err)
	}
}
