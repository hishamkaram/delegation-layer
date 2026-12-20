package verification

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/verification/internal/diagnostics"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/verification/internal/probe"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/verification/internal/scenario"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

func WorkspaceVerificationUsesCapturedEnvironment(t *testing.T, open scenario.OpenStore) {
	ambient, selected := supervisorfixturepaths.CanonicalTempDir(t), supervisorfixturepaths.CanonicalTempDir(t)
	probe.Write(t, filepath.Join(ambient, probe.Name), "ambient")
	probe.Write(t, filepath.Join(selected, probe.Name), "selected")
	t.Setenv("PATH", ambient)
	t.Setenv("VERIFICATION_MARKER", "ambient")
	t.Setenv("VERIFICATION_AMBIENT_ONLY", "leaked")
	t.Chdir(ambient)
	environment := []string{"PATH=" + selected, "VERIFICATION_MARKER=selected", "PWD=" + ambient}
	for _, argv0 := range []string{probe.Name, filepath.Join(selected, probe.Name)} {
		store, operation, workdir := scenario.New(t, open, []string{argv0})
		candidate, err := scenario.Run(t, store, operation, environment)
		if err != nil || candidate.Status != "succeeded" || candidate.CommandExit == nil || *candidate.CommandExit != 0 {
			t.Fatalf("verification %q = %+v, %v; want success", argv0, candidate, err)
		}
		want := "selected marker=selected ambient=unset pwd=" + workdir
		if got := diagnostics.Stdout(t, store, operation); got != want {
			t.Fatalf("verification %q child observed %q; want %q", argv0, got, want)
		}
	}
}

func WorkspaceVerificationRelativeExplicitPathUsesCheckoutDirectory(t *testing.T, open scenario.OpenStore) {
	ambient := supervisorfixturepaths.CanonicalTempDir(t)
	probe.Write(t, filepath.Join(ambient, probe.Name), "ambient")
	t.Chdir(ambient)
	store, operation, workdir := scenario.New(t, open, []string{"./" + probe.Name})
	probe.Write(t, filepath.Join(workdir, probe.Name), "checkout")
	candidate, err := scenario.Run(t, store, operation, []string{})
	if err != nil || candidate.Status != "succeeded" {
		t.Fatalf("relative explicit verification = %+v, %v; want success", candidate, err)
	}
	if got, want := diagnostics.Stdout(t, store, operation), "checkout marker=unset ambient=unset pwd="+workdir; got != want {
		t.Fatalf("relative explicit verification observed %q; want %q", got, want)
	}
}

func WorkspaceVerificationMissingOrEmptyPathDoesNotInheritAmbient(t *testing.T, open scenario.OpenStore) {
	ambient := supervisorfixturepaths.CanonicalTempDir(t)
	probe.Write(t, filepath.Join(ambient, probe.Name), "ambient")
	t.Setenv("PATH", ambient)
	t.Chdir(ambient)
	for _, environment := range [][]string{{}, {"PATH="}, {"VERIFICATION_MARKER=selected"}} {
		store, operation, _ := scenario.New(t, open, []string{probe.Name})
		candidate, err := scenario.Run(t, store, operation, environment)
		if !errors.Is(err, exec.ErrNotFound) || candidate.CommandExit != nil || len(candidate.Artifacts) != 0 {
			t.Fatalf("verification with %q = %+v, %v; want not found", environment, candidate, err)
		}
		assertVerificationLookupError(t, err)
		diagnostics.AssertClosed(t, store, operation)
	}
}

func WorkspaceVerificationRelativeSearchRetainsErrDot(t *testing.T, open scenario.OpenStore) {
	ambient := supervisorfixturepaths.CanonicalTempDir(t)
	probe.Write(t, filepath.Join(ambient, probe.Name), "ambient")
	t.Chdir(ambient)
	store, operation, _ := scenario.New(t, open, []string{probe.Name})
	candidate, err := scenario.Run(t, store, operation, []string{"PATH=."})
	if !errors.Is(err, exec.ErrDot) || candidate.CommandExit != nil || len(candidate.Artifacts) != 0 {
		t.Fatalf("relative search verification = %+v, %v; want ErrDot", candidate, err)
	}
	assertVerificationLookupError(t, err)
	diagnostics.AssertClosed(t, store, operation)
}

func WorkspaceVerificationDiagnosticSetupFailurePrecedesLookup(t *testing.T, open scenario.OpenStore) {
	for _, existing := range []string{"stdout", "stderr"} {
		store, operation, _ := scenario.New(t, open, []string{probe.Name})
		scratch := workspaceoperation.ScratchPath(store.Root, operation.Request().OperationID)
		if err := os.MkdirAll(scratch, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(scratch, existing), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		candidate, err := scenario.Run(t, store, operation, []string{})
		if !errors.Is(err, os.ErrExist) || errors.Is(err, exec.ErrNotFound) || candidate.CommandExit != nil {
			t.Fatalf("existing %s diagnostic = %+v, %v; want setup failure before lookup", existing, candidate, err)
		}
	}
}

func WorkspaceVerificationSelectedErrDotOptOutDoesNotSearchAmbientPath(t *testing.T, open scenario.OpenStore) {
	ambient := supervisorfixturepaths.CanonicalTempDir(t)
	probe.Write(t, filepath.Join(ambient, probe.Name), "ambient")
	t.Setenv("PATH", ambient)
	t.Chdir(ambient)
	store, operation, _ := scenario.New(t, open, []string{probe.Name})
	candidate, err := scenario.Run(t, store, operation, []string{"PATH=.", "GODEBUG=execerrdot=0"})
	causeassert.Require(t, "checkout-relative launch", err, os.ErrNotExist)
	if candidate.CommandExit != nil {
		t.Fatalf("opt-out verification = %+v, %v; want the checkout-relative launch to be missing", candidate, err)
	}
}

// assertVerificationLookupError requires the native lookup error for the
// requested program name, as exec.Command reports it from Start.
func assertVerificationLookupError(t *testing.T, err error) {
	t.Helper()
	var lookupErr *exec.Error
	if !errors.As(err, &lookupErr) || lookupErr.Name != probe.Name {
		t.Fatalf("verification lost the native lookup error: %v", err)
	}
}
