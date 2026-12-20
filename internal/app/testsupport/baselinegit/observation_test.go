package baselinegit

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	lineagefixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/lineage"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
)

func TestBaselineGitShimObservationsRequireCompleteRecords(t *testing.T) {
	baseline := capturecontract.TurnBaseline{TreeOID: "1111111111111111111111111111111111111111"}
	cases := map[string]struct {
		files map[string]string
		check func(Shim) error
	}{
		"missing pin":        {check: func(s Shim) error { return s.Pinned(baseline, "lead\n") }},
		"partial pin":        {files: map[string]string{"pin-ref": baseline.TreeOID + "\n", "pin-lead.partial": "lead\n"}, check: func(s Shim) error { return s.Pinned(baseline, "lead\n") }},
		"other tree":         {files: map[string]string{"pin-ref": "2222222222222222222222222222222222222222\n", "pin-lead": "lead\n"}, check: func(s Shim) error { return s.Pinned(baseline, "lead\n") }},
		"other lead":         {files: map[string]string{"pin-ref": baseline.TreeOID + "\n", "pin-lead": "other\n"}, check: func(s Shim) error { return s.Pinned(baseline, "lead\n") }},
		"missing held query": {files: map[string]string{"held-ref.partial": ""}, check: Shim.HeldRefAbsent},
		"held ref present":   {files: map[string]string{"held-ref": "refs/delegate/pinned\n"}, check: Shim.HeldRefAbsent},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			shim := Shim{observations: t.TempDir()}
			for file, content := range test.files {
				lineagefixture.Write(t, filepath.Join(shim.observations, file), content)
			}
			if err := test.check(shim); err == nil {
				t.Fatal("accepted a missing, partial or wrong shim observation")
			}
		})
	}
	complete := Shim{observations: t.TempDir()}
	lineagefixture.Write(t, filepath.Join(complete.observations, "pin-ref"), baseline.TreeOID+"\n")
	lineagefixture.Write(t, filepath.Join(complete.observations, "pin-lead"), "lead\n")
	lineagefixture.Write(t, filepath.Join(complete.observations, "held-ref"), "")
	if err := errors.Join(complete.Pinned(baseline, "lead\n"), complete.HeldRefAbsent()); err != nil {
		t.Fatalf("complete shim observations: %v", err)
	}
}

// The real shim's held branch must announce readiness only after its ref query
// recorded successfully. A held file stands in for the hold FIFO, so every
// case is finite; the lineage's native scope owns each Start and Wait.
func TestBaselineGitShimHeldQueryFaultsWithholdReadiness(t *testing.T) {
	lineage := lineagefixture.New(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(lineage.Root, "git-shim")
	if err = os.Mkdir(shim, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(shim, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		directory string
		prepare   func(t *testing.T, observations string)
		exit      int
	}{
		"query succeeds":    {directory: lineage.Main, exit: 91},
		"Git query fails":   {directory: filepath.Join(lineage.Root, "absent"), exit: 94},
		"record move fails": {directory: lineage.Main, exit: 94, prepare: blockBaselineHeldRecord},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			observations, ready, hold := t.TempDir(), filepath.Join(t.TempDir(), "ready"), filepath.Join(t.TempDir(), "hold")
			lineagefixture.Write(t, hold, "release\n")
			if test.prepare != nil {
				test.prepare(t, observations)
			}
			command := exec.Command(filepath.Join(shim, "git"), "-C", test.directory, "add", "--sparse", "-A")
			command.Env = append(os.Environ(), "DELEGATE_BASELINE_REAL_GIT="+realGit, "DELEGATE_BASELINE_OBSERVATIONS="+observations,
				"DELEGATE_BASELINE_REF=refs/delegate/fixture/baselines/1", "DELEGATE_BASELINE_READY_FIFO="+ready, "DELEGATE_BASELINE_HOLD_FIFO="+hold)
			runErr := lineage.Launch(command)
			assertBaselineHeldReadiness(t, Shim{observations: observations}, ready, test.exit == 91)
			if command.ProcessState == nil || command.ProcessState.ExitCode() != test.exit || !lineagefixture.OrdinaryExit(runErr) {
				t.Fatalf("shim joined exit = %v, want %d: %v", command.ProcessState, test.exit, runErr)
			}
		})
	}
}

// A nonempty directory at the moved name's target makes only the record move
// fail; the final name is then a directory, never an absent-ref record.
func blockBaselineHeldRecord(t *testing.T, observations string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(observations, "held-ref", "held-ref.partial", "occupied"), 0o700); err != nil {
		t.Fatal(err)
	}
}

// A held query announces readiness and records absence only when it succeeded;
// otherwise neither the marker nor an absent-ref record exists.
func assertBaselineHeldReadiness(t *testing.T, shim Shim, ready string, succeeded bool) {
	t.Helper()
	announced, readErr := os.ReadFile(ready)
	held := shim.HeldRefAbsent()
	if succeeded && (string(announced) != "ready" || held != nil) {
		t.Fatalf("successful held query: ready=%q,%v held=%v", announced, readErr, held)
	}
	if !succeeded && (!errors.Is(readErr, os.ErrNotExist) || held == nil) {
		t.Fatalf("failed held query announced readiness or absence: ready=%q,%v held=%v", announced, readErr, held)
	}
}
