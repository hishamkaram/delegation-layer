package entry

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/policy"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
)

func TestUnreadablePackageMetadataPreservesIntactSelectedReleaseOnly(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	base, err := activation.Directory()
	if err != nil {
		t.Fatal(err)
	}
	i := activation.Installation{Channel: "npm", Bin: filepath.Join(base, "npm", "bin"), Source: filepath.Join(home, "missing", "launch.mjs")}
	parent, err := selector.Prepare(i)
	if err != nil {
		t.Fatal(err)
	}
	selected := filepath.Join(parent, "0.14.2-installed")
	if err = os.Mkdir(selected, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"delegate", "delegate-run", "pueue", "pueued"} {
		if err = os.WriteFile(filepath.Join(selected, role), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.Symlink(selected, i.Bin); err != nil {
		t.Fatal(err)
	}
	s := Selection{Self: filepath.Join(selected, "delegate"), Installation: i}
	root := filepath.Join(home, "root")
	start := func() error {
		state, e := activation.Read()
		if e != nil {
			return e
		}
		_, e = s.Startup(t.Context(), state, root, false)
		return e
	}
	if err = start(); err != nil {
		t.Fatalf("metadata outage blocked the selected installation: %v", err)
	}
	if err = os.Remove(filepath.Join(selected, "delegate-run")); err != nil {
		t.Fatal(err)
	}
	if err = start(); err == nil {
		t.Fatal("failed open on incomplete selection")
	}
}

// recorder is an executable that writes the arguments of each call to a file.
func recorder(t *testing.T, path string) (calls func() string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "calls")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho \"$@\" >> '"+log+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return func() string {
		data, err := os.ReadFile(log)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(data)
	}
}

func cleanHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	return home
}

// managedNPM installs release 0.14.2 beside an npm package of release 0.15.0.
func managedNPM(t *testing.T, home string) (i activation.Installation, selected string) {
	t.Helper()
	base, err := activation.Directory()
	if err != nil {
		t.Fatal(err)
	}
	pack := filepath.Join(home, "package")
	i = activation.Installation{Channel: "npm", Bin: filepath.Join(base, "npm", "bin"), Node: filepath.Join(pack, "node"), Source: filepath.Join(pack, "scripts", "installer", "cli", "launch.mjs")}
	if err = os.Mkdir(pack, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"delegation-layer","version":"0.15.0","bin":{"delegate":"scripts/installer/cli/launch.mjs"}}`
	if err = os.WriteFile(filepath.Join(pack, "package.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	parent, err := selector.Prepare(i)
	if err != nil {
		t.Fatal(err)
	}
	selected = filepath.Join(parent, "0.14.2-installed")
	for _, role := range []string{"delegate", "delegate-run", "pueue", "pueued"} {
		recorder(t, filepath.Join(selected, role))
	}
	if err = os.Symlink(selected, i.Bin); err != nil {
		t.Fatal(err)
	}
	return i, selected
}

func TestOnlyAStartThatAsksForWorkAppliesAReadyUpdate(t *testing.T) {
	for command, applies := range map[string]bool{"tui": false, "dispatch": true} {
		t.Run(command, func(t *testing.T) {
			home := cleanHome(t)
			root := filepath.Join(home, "root")
			i, selected := managedNPM(t, home)
			calls := recorder(t, i.Node)
			state, err := activation.Read()
			if err != nil {
				t.Fatal(err)
			}
			s := Selection{Self: filepath.Join(home, "launcher"), Installation: i}
			target, err := s.Startup(t.Context(), state, root, KeepsTasks(commandinput.Values{Command: command}))
			if err != nil || target != filepath.Join(selected, "delegate") {
				t.Fatalf("the selected release does not run: %q %v", target, err)
			}
			if got := calls(); strings.Contains(got, "--activate-package") != applies {
				t.Fatalf("update calls: %q", got)
			}
			// New work from the screen needs this root to belong to the release.
			state, err = activation.Read()
			if bound, found := state.Binding(root); err != nil || !found || bound != i {
				t.Fatalf("root binding: %+v %v %v", bound, found, err)
			}
		})
	}
}

// printed returns what call writes to the terminal beside its results.
func printed(t *testing.T, call func()) string {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stderr
	os.Stderr = file
	defer func() { os.Stderr = previous }()
	call()
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestOnlyTheReleaseInUseMentionsAReadyUpdate(t *testing.T) {
	home := cleanHome(t)
	i, selected := managedNPM(t, home)
	root := filepath.Join(home, "root")
	offer := &activation.Change{Phase: activation.Offered, Installation: i, Roots: []string{root}}
	for self, want := range map[string]string{filepath.Join(home, "launcher"): "", filepath.Join(selected, "delegate"): updateReady + "\n"} {
		for _, change := range []*activation.Change{nil, offer} {
			state, err := activation.Read()
			if err != nil {
				t.Fatal(err)
			}
			state.Change = change
			got := printed(t, func() {
				if _, err := (Selection{Self: self, Installation: i}).Startup(t.Context(), state, root, true); err != nil {
					t.Error(err)
				}
			})
			if got != want {
				t.Errorf("%s with offer %v printed %q", self, change != nil, got)
			}
		}
	}
}

func TestAFirstInstallFromTheScreenLetsTasksFinish(t *testing.T) {
	for _, test := range []struct {
		command string
		saved   policy.Tasks
		waits   bool
	}{{"tui", policy.Cancel, true}, {"tui", policy.Manual, false}, {"tui", policy.Ask, false}, {"dispatch", policy.Cancel, false}} {
		t.Run(test.command+" "+string(test.saved), func(t *testing.T) {
			home := cleanHome(t)
			opt := filepath.Join(home, "opt", "delegation-layer")
			s := Selection{Formula: true, Self: filepath.Join(opt, "bin", "delegate")}
			s.Installation = activation.Installation{Channel: "homebrew", Source: s.Self, Bin: filepath.Join(home, "managed", "bin")}
			calls := recorder(t, s.Self)
			archive := "delegation-layer_0.15.0_" + map[string]string{"darwin": "Darwin", "linux": "Linux"}[runtime.GOOS] + "_" + runtime.GOARCH + ".tar.gz"
			if err := os.Mkdir(filepath.Join(opt, "libexec"), 0o700); err != nil {
				t.Fatal(err)
			}
			descriptor := fmt.Sprintf(`{"version":"0.15.0","archive":%q,"sha256":%q}`, archive, strings.Repeat("f", 64))
			if err := os.WriteFile(filepath.Join(opt, "libexec", "delegate-release.json"), []byte(descriptor), 0o600); err != nil {
				t.Fatal(err)
			}
			// The recorder installs nothing, so the handoff itself cannot follow.
			var state activation.State
			state.SetPreference(s.Installation.Bin, test.saved)
			keep := KeepsTasks(commandinput.Values{Command: test.command})
			if _, err := s.Startup(t.Context(), state, filepath.Join(home, "root"), keep); err == nil {
				t.Fatal("handed off to a release that was not installed")
			}
			got := calls()
			if !strings.Contains(got, "upgrade --channel homebrew") || strings.Contains(got, "--tasks=wait") != test.waits {
				t.Fatalf("install call: %q", got)
			}
			// Until the person decides, the next start says what it waits for.
			state.Change = &activation.Change{Phase: activation.Offered, Installation: s.Installation}
			if _, err := s.Startup(t.Context(), state, filepath.Join(home, "root"), keep); !slices.Contains(diagnostic.Codes(err), diagnostic.Pending) || calls() != got {
				t.Fatalf("a start beside a waiting first release: %v", err)
			}
		})
	}
}
