package baselinegit

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testpipe"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
)

// Shim is the PATH entry for production baseline Git. It runs
// inside the task's supervised launches, so it observes Git state while the
// guardian is live without an independent query. It runs the real Git for
// each observation and renames the complete output into place before it
// returns or announces readiness; partial output never has the final name.
type Shim struct{ bin, observations string }

const script = `#!/bin/sh
real=$DELEGATE_BASELINE_REAL_GIT
out=$DELEGATE_BASELINE_OBSERVATIONS
ref=$DELEGATE_BASELINE_REF
if [ $# -eq 7 ] && [ "$1" = -C ] && [ "$3" = update-ref ] && [ "$4" = --no-deref ] && [ "$5" = "$ref" ]; then
  "$real" "$@" || exit
  "$real" -C "$2" --no-replace-objects for-each-ref --format='%(objectname)' "$ref" > "$out/pin-ref.partial" &&
    "$real" -C "$2" --no-replace-objects cat-file blob "$ref:lead.txt" > "$out/pin-lead.partial" &&
    mv "$out/pin-lead.partial" "$out/pin-lead" && mv "$out/pin-ref.partial" "$out/pin-ref" || exit 93
  exit 0
fi
if [ -n "$DELEGATE_BASELINE_HOLD_FIFO" ] && [ "$1" = -C ] && [ "$3" = add ] && [ "$4" = --sparse ] && [ "$5" = -A ]; then
  "$real" -C "$2" --no-replace-objects for-each-ref --format='%(refname)' "$ref" > "$out/held-ref.partial" &&
    mv "$out/held-ref.partial" "$out/held-ref" || exit 94
  printf ready > "$DELEGATE_BASELINE_READY_FIFO"
  IFS= read -r token < "$DELEGATE_BASELINE_HOLD_FIFO"
  exit 91
fi
exec "$real" "$@"
`

// Install observes ref, the turn's exact baseline ref, at
// production PinTurnBaseline's create-only update-ref argv.
func Install(t *testing.T, root, ref string) Shim {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	shim := Shim{bin: filepath.Join(root, "git-shim"), observations: filepath.Join(root, "git-observations")}
	for _, directory := range []string{shim.bin, shim.observations} {
		if err = os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.WriteFile(filepath.Join(shim.bin, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DELEGATE_BASELINE_REAL_GIT", realGit)
	t.Setenv("DELEGATE_BASELINE_OBSERVATIONS", shim.observations)
	t.Setenv("DELEGATE_BASELINE_REF", ref)
	t.Setenv("PATH", shim.bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return shim
}

// Pinned reads, in process, what the shim observed after production Pinned
// baseline: the raw ref names the journal tree, whose lead.txt holds lead.
func (s Shim) Pinned(baseline capturecontract.TurnBaseline, lead string) error {
	ref, err := os.ReadFile(filepath.Join(s.observations, "pin-ref"))
	if err != nil {
		return fmt.Errorf("baseline pin was not observed before provider Start: %w", err)
	}
	content, err := os.ReadFile(filepath.Join(s.observations, "pin-lead"))
	if err != nil {
		return fmt.Errorf("baseline pin observation is incomplete: %w", err)
	}
	if string(ref) != baseline.TreeOID+"\n" || string(content) != lead {
		return fmt.Errorf("baseline is not pinned with the Lead edit: ref=%q lead=%q, want tree %s", ref, content, baseline.TreeOID)
	}
	return nil
}

// HeldRefAbsent reads the ref query the shim completed before it announced
// the held capture. A missing record is a failed observation, not absence.
func (s Shim) HeldRefAbsent() error {
	refs, err := os.ReadFile(filepath.Join(s.observations, "held-ref"))
	if err != nil {
		return fmt.Errorf("held baseline Git did not record its ref query: %w", err)
	}
	if len(refs) != 0 {
		return fmt.Errorf("baseline ref was pinned before the held capture: %q", refs)
	}
	return nil
}

// Hold holds the shim's baseline capture `add` until
// the returned hold FIFO is written; the ready FIFO announces entry.
func Hold(t *testing.T, shim Shim) (*os.File, *os.File) {
	t.Helper()
	ready := fifo(t, filepath.Join(shim.bin, "ready"))
	hold := fifo(t, filepath.Join(shim.bin, "hold"))
	t.Setenv("DELEGATE_BASELINE_READY_FIFO", ready.Name())
	t.Setenv("DELEGATE_BASELINE_HOLD_FIFO", hold.Name())
	return ready, hold
}

func fifo(t *testing.T, path string) *os.File {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { testpipe.CheckClose(t, file.Close()) })
	return file
}

// Recorded opens the observation paths inherited by a guardian-launched worker.
func Recorded() Shim { return Shim{observations: os.Getenv("DELEGATE_BASELINE_OBSERVATIONS")} }
