package notification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
)

func watchFixture(t *testing.T, channel string) (activation.Binding, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := filepath.Join(home, "bin")
	if err := os.Mkdir(filepath.Join(home, "0.14.0-active"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("0.14.0-active", bin); err != nil {
		t.Fatal(err)
	}
	i := activation.Installation{Channel: channel, Bin: bin}
	metadata := filepath.Join(home, "package.json")
	if channel == "npm" {
		i.Source = filepath.Join(home, "scripts/installer/cli/launch.mjs")
		i.Node = filepath.Join(home, "node")
	} else {
		opt := filepath.Join(home, "opt", "delegation-layer")
		i.Source = filepath.Join(opt, "bin", "delegate")
		metadata = filepath.Join(opt, "libexec", "delegate-release.json")
		if err := os.MkdirAll(filepath.Dir(metadata), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return activation.Binding{Root: filepath.Join(home, "custom state"), Installation: i}, metadata
}

func bindWatcher(t *testing.T, b activation.Binding, pending bool) {
	t.Helper()
	state := activation.State{Schema: 1, Bindings: []activation.Binding{b}}
	if pending {
		state.Change = &activation.Change{
			Operation: "upgrade-v1:" + strings.Repeat("a", 32), Phase: activation.Offered,
			Roots: []string{b.Root}, Installation: b.Installation, Target: b.Root + "-next", Plan: json.RawMessage("{}"),
		}
	}
	if err := activation.WithLease(t.Context(), func(l *activation.Lease) error { return l.Save(state) }); err != nil {
		t.Fatal(err)
	}
}

func TestWatcherSubmitsBoundRootOnlyWhenEligible(t *testing.T) {
	for _, channel := range []string{"npm", "homebrew"} {
		t.Run(channel, func(t *testing.T) {
			b, metadata := watchFixture(t, channel)
			i := b.Installation
			data := `{"name":"delegation-layer","version":"0.14.1","bin":{"delegate":"scripts/installer/cli/launch.mjs"}}`
			want := []string{i.Node, i.Source, "--activate-package", "--root", b.Root}
			if channel == "homebrew" {
				osName := map[string]string{"darwin": "Darwin", "linux": "Linux"}[runtime.GOOS]
				archive := "delegation-layer_0.14.1_" + osName + "_" + runtime.GOARCH + ".tar.gz"
				digest := strings.Repeat("a", 64)
				data = fmt.Sprintf(`{"version":"0.14.1","archive":%q,"sha256":%q}`, archive, digest)
				want = []string{
					i.Source, "upgrade", "--archive", filepath.Join(filepath.Dir(metadata), archive),
					"--archive-sha256", digest, "--install-dir", i.Bin, "--source", i.Source, "--channel", "homebrew", "--root", b.Root,
				}
			}
			if err := os.WriteFile(metadata, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			var calls int
			w := watcher{root: b.Root, start: func(_ context.Context, runner string, argv []string) error {
				calls++
				if runner != filepath.Join(i.Bin, "delegate-run") || !slices.Equal(argv, want) {
					t.Errorf("submitted runner %q argv %q, want %q", runner, argv, want)
				}
				return nil
			}}
			check := func(wantCalls int) {
				t.Helper()
				if err := w.inspect(t.Context()); err != nil || calls != wantCalls {
					t.Fatalf("submissions %d, want %d, error %v", calls, wantCalls, err)
				}
			}
			check(0) // No recorded binding.
			disabled := b
			disabled.Installation.Source = ""
			bindWatcher(t, disabled, false)
			check(0)
			bindWatcher(t, b, true)
			check(0) // An upgrade is already pending.
			bindWatcher(t, b, false)
			check(1)
			check(1)
		})
	}
}

func TestUncertainNpmSubmissionSuppressesOnlyThatRelease(t *testing.T) {
	b, metadata := watchFixture(t, "npm")
	bindWatcher(t, b, false)
	uncertain := errors.New("submission outcome unknown")
	var calls int
	w := watcher{root: b.Root, start: func(context.Context, string, []string) error {
		calls++
		return uncertain
	}}
	check := func(version string, wantCalls int, expected error) {
		t.Helper()
		data := fmt.Sprintf(`{"name":"delegation-layer","version":%q,"bin":{"delegate":"scripts/installer/cli/launch.mjs"}}`, version)
		if err := os.WriteFile(metadata, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		err := w.inspect(t.Context())
		if expected != nil {
			if got := diagnostic.Codes(err); len(got) != 1 || got[0] != "package_submission_unconfirmed" {
				t.Errorf("submission uncertainty lost: %v", got)
			}
		}
		if !errors.Is(err, expected) || calls != wantCalls {
			t.Fatalf("version %s: submissions %d, error %v; want %d and %v", version, calls, err, wantCalls, expected)
		}
	}
	check("0.14.0", 0, nil)
	check("0.14.1", 1, uncertain)
	check("0.14.1", 1, nil)
	if err := os.Remove(metadata); err != nil {
		t.Fatal(err)
	}
	if err := w.inspect(t.Context()); !errors.Is(err, os.ErrNotExist) || calls != 1 {
		t.Fatalf("unavailable package metadata: submissions %d, error %v", calls, err)
	}
	check("0.14.1", 1, nil)
	check("0.14.2", 2, uncertain)
	check("0.14.2", 2, nil)
	check("0.14.1", 2, nil)
}
