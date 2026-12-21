package nativecli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	clienv "github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/environment"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/liveconfig"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/liveturn"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

type liveHost struct{ *Fixture }

func (h liveHost) Daemon() string         { return h.originalDaemon }
func (h liveHost) RequireIdentity() error { return h.requireDeletionIdentity() }

func newRuntimeRestartOrphanCLIFixture(t *testing.T, client, daemon string, original []string, live bool) *Fixture {
	t.Helper()
	if !live {
		return New(t, client, daemon, filepath.Join("..", "..", "..", ".."))
	}
	home, present := liveconfig.Value(original, "HOME")
	if !present || !filepath.IsAbs(home) {
		t.Fatal("explicit live Codex verification requires the original absolute native HOME")
	}
	parent, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatalf("explicit live Codex fixture cannot resolve the native HOME: %v", err)
	}
	// Codex owns native temporary/runtime roots, including /tmp. Keep Delegate
	// state in this short owned sibling of native settings and the workspace.
	// The native HOME spelling and all provider settings remain unchanged.
	return newRuntimeRestartCLINativeAtParent(t, client, daemon, parent, ".d-", filepath.Join("..", "..", "..", ".."))
}

func newRuntimeRestartLiveCodex(t *testing.T, fixture *Fixture, original []string) *liveturn.Turn {
	t.Helper()
	if _, err := exec.LookPath("codex"); err != nil {
		t.Fatal("explicit live Codex verification requires the user's installed Codex CLI on the original PATH")
	}
	home, present := liveconfig.Value(original, "HOME")
	if !present || !filepath.IsAbs(home) {
		t.Fatal("explicit live Codex verification requires the original absolute native HOME")
	}
	fixture.environment = liveconfig.Environment(original, fixture.bin, fixture.originalClient)

	live := liveturn.New(t, liveHost{fixture})
	fixture.closeTasks = func(ctx context.Context) error { return live.Close(t, ctx) }
	return live
}

func TestRuntimeRestartLiveCodexFixtureUsesNativeHomeOnlyWhenRequested(t *testing.T) {
	home := t.TempDir()
	alias := filepath.Join(t.TempDir(), "native-home")
	if err := os.Symlink(home, alias); err != nil {
		t.Fatal(err)
	}
	canonicalHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(home, "native-settings")
	settings := []byte("owned by the native user")
	if err = os.WriteFile(marker, settings, 0o600); err != nil {
		t.Fatal(err)
	}
	original := []string{"HOME=" + alias, "CODEX_HOME=" + filepath.Join(home, ".codex"), "TMPDIR=" + filepath.Join(home, "runtime")}
	snapshot := slices.Clone(original)
	for _, live := range []bool{false, true} {
		var base string
		t.Run(map[bool]string{false: "default", true: "explicit live"}[live], func(t *testing.T) {
			fixture := newRuntimeRestartOrphanCLIFixture(t, "/selected/pueue", "/selected/pueued", original, live)
			base = fixture.base
			parent, prefix := canonicalHome, ".d-"
			if !live {
				parent, err = filepath.EvalSymlinks("/tmp")
				if err != nil {
					t.Fatal(err)
				}
				prefix = "dlr-"
			}
			assertRuntimeRestartCLIFixturePlacement(t, fixture, parent, prefix)
		})
		if _, statErr := os.Lstat(base); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("constructor cleanup did not remove only its owned base: %v", statErr)
		}
	}
	if !slices.Equal(original, snapshot) {
		t.Fatal("fixture selection changed the original native provider environment")
	}
	if got, readErr := os.ReadFile(marker); readErr != nil || !bytes.Equal(got, settings) {
		t.Fatalf("fixture cleanup changed native user settings: %v", readErr)
	}
}

func assertRuntimeRestartCLIFixturePlacement(t *testing.T, fixture *Fixture, parent, prefix string) {
	t.Helper()
	if filepath.Dir(fixture.base) != parent || !strings.HasPrefix(filepath.Base(fixture.base), prefix) || fixture.root != filepath.Join(fixture.base, "state") || fixture.bin != filepath.Join(fixture.base, "bin") {
		t.Fatal("fixture changed its selected canonical parent or owned state/install layout")
	}
	parentInfo, err := os.Stat(parent)
	if err != nil || fixture.parentInfo == nil || !os.SameFile(parentInfo, fixture.parentInfo) {
		t.Fatalf("constructor did not retain the selected native parent identity: %v", err)
	}
	if err = fixture.requireDeletionIdentity(); err != nil {
		t.Fatalf("constructor did not pin its owned base for cleanup: %v", err)
	}
}

func TestRuntimeRestartLiveCodexTaskControlRequiresOriginalRoot(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("finite control marker fixture requires a supported Unix host")
	}
	for _, variant := range []string{"replaced valid root", "different original RootID"} {
		t.Run(variant, func(t *testing.T) {
			fixture, taskID, foreign, marker := runtimeRestartLiveCodexRootGuardFixture(t)

			liveturn.AssertRootGuard(t, liveHost{fixture}, taskID, marker, func() {
				if variant == "replaced valid root" {
					replaceRuntimeRestartLiveCodexRoot(t, fixture.root, foreign.Root)
				} else {
					// Independently exercise the RootID boundary even when the pinned
					// directory itself is unchanged and contains a valid open task.
					fixture.rootID = foreign.RootID
				}
			})
		})
	}
}

func runtimeRestartLiveCodexRootGuardFixture(t *testing.T) (*Fixture, string, *taskdir.Store, string) {
	t.Helper()
	original, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	foreign, foreignTask, _ := lifecyclefixture.NewAppTestTask(t, false)
	if original.RootID == foreign.RootID || td.TaskID != foreignTask.TaskID {
		t.Fatal("root guard fixture requires distinct legitimate roots with the same open task ID")
	}
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "control-started")
	program := "#!/bin/sh\nset -eu\nprintf '%s\\n' \"$1\" >> \"$DELEGATE_TEST_TASK_CONTROL_MARKER\"\nprintf '{\"schema_version\":1,\"command\":\"%s\",\"root_id\":\"" + original.RootID + "\",\"task_id\":\"" + td.TaskID + "\"}\\n' \"$1\"\nif [ \"$1\" = cancel ]; then exit 1; fi\n"
	if err := os.WriteFile(filepath.Join(bin, "delegate"), []byte(program), 0o700); err != nil {
		t.Fatal(err)
	}
	fixture := &Fixture{
		root: original.Root, rootID: original.RootID, bin: bin,
		environment: clienv.Merge(os.Environ(), map[string]string{"DELEGATE_TEST_TASK_CONTROL_MARKER": marker}),
	}
	fixture.pinRoot(t)
	t.Cleanup(func() {
		if err := fixture.closePins(); err != nil {
			t.Error(err)
		}
	})

	return fixture, td.TaskID, foreign, marker
}

func replaceRuntimeRestartLiveCodexRoot(t *testing.T, original, foreign string) {
	t.Helper()
	backup := original + ".original"
	originalMoved, foreignMoved := false, false
	t.Cleanup(func() {
		if foreignMoved {
			if err := os.Rename(original, foreign); err != nil {
				t.Error(err)
				return
			}
		}
		if originalMoved {
			if err := os.Rename(backup, original); err != nil {
				t.Error(err)
			}
		}
	})
	if err := os.Rename(original, backup); err != nil {
		t.Fatal(err)
	}
	originalMoved = true
	if err := os.Rename(foreign, original); err != nil {
		t.Fatal(err)
	}
	foreignMoved = true
}
