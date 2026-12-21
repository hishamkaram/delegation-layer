package nativecli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/environment"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// Fixture owns its directory pins, built candidates and recorded subjects.
// An unresolved closure keeps the files; it never starts anything to clean up.
type Fixture struct {
	base, root, bin, sourceRoot    string
	originalClient, originalDaemon string
	environment                    []string
	basePin, rootPin               *os.File
	parentInfo                     os.FileInfo
	// An admitted task must close before infrastructure or paths can close.
	closeTasks     func(context.Context) error
	started        bool
	rootID         string
	startups       []infrastartup.StartupReference
	originalOwner  processidentity.ProcessRef
	cleanupOwner   infrastartup.StartupReference
	cleanupProcess processidentity.ProcessRef
}

func New(t *testing.T, client, daemon, module string) *Fixture {
	t.Helper()
	return newRuntimeRestartCLINativeAtParent(t, client, daemon, "/tmp", "dlr-", module)
}

func newRuntimeRestartCLINativeAtParent(t *testing.T, client, daemon, parent, prefix, module string) *Fixture {
	t.Helper()
	fixture := &Fixture{originalClient: client, originalDaemon: daemon}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 90*time.Second)
		defer cancel()
		cleanupErr := fixture.cleanup(ctx)
		if cleanupErr != nil {
			t.Errorf("retained public CLI fixture %s after unresolved cleanup: %v", fixture.base, cleanupErr)
		}
	})
	base, err := os.MkdirTemp(parent, prefix)
	if err != nil {
		t.Fatal(err)
	}
	fixture.base = base
	resolved, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	fixture.base = resolved
	fixture.basePin, err = os.Open(fixture.base)
	if err != nil {
		t.Fatal(err)
	}
	fixture.parentInfo, err = os.Stat(filepath.Dir(fixture.base))
	if err != nil {
		t.Fatal(err)
	}
	fixture.root, fixture.bin = filepath.Join(fixture.base, "state"), filepath.Join(fixture.base, "bin")
	home := filepath.Join(fixture.base, "home")
	for _, path := range []string{fixture.bin, home} {
		if mkdirErr := os.Mkdir(path, 0o700); mkdirErr != nil {
			t.Fatal(mkdirErr)
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	fixture.sourceRoot = module
	if !filepath.IsAbs(module) {
		fixture.sourceRoot = filepath.Clean(filepath.Join(cwd, module))
	}
	fixture.environment = environment.Merge(os.Environ(), map[string]string{
		"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_DATA_HOME": filepath.Join(home, ".local", "share"),
		"PATH": fixture.bin + string(os.PathListSeparator) + filepath.Dir(client) + string(os.PathListSeparator) + "/usr/bin:/bin",
	})
	return fixture
}

func (f *Fixture) Root() string          { return f.root }
func (f *Fixture) RootID() string        { return f.rootID }
func (f *Fixture) Base() string          { return f.base }
func (f *Fixture) Bin() string           { return f.bin }
func (f *Fixture) Client() string        { return f.originalClient }
func (f *Fixture) Environment() []string { return slices.Clone(f.environment) }
