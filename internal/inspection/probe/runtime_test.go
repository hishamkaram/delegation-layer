package probe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
)

type runtimeTestStopper struct{}

func (runtimeTestStopper) PrepareBudget(time.Time) (expiry.BudgetRequest, error) {
	return func(context.Context) error { return nil }, nil
}

func TestRuntimeCapabilityNeverRunsVersionCommand(t *testing.T) {
	root := filepath.Join(t.TempDir(), "installed CLI's directory")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	path := writeRuntimeCLI(t, root, "--sandbox --output")
	definition := runtimeDefinition(t, root, path, []string{"--sandbox", "--output"})
	facts, err := runRuntimeProbe(t, definition)
	if err != nil {
		t.Fatalf("usable CLI without a version command was refused: %v", err)
	}
	if facts != (providerfacts.RuntimeFacts{Executable: definition.Executable}) {
		t.Fatalf("runtime facts = %+v, want path-only observation", facts)
	}
	if invoked := runtimeCLIInvocations(t, root); invoked != "--help\n" {
		t.Fatalf("provider invocations = %q, want only the required help exchange", invoked)
	}
}

func TestRuntimeCapabilityRejectsRequiredHelpOverflow(t *testing.T) {
	root := t.TempDir()
	path := writeRuntimeCLI(t, root, "--sandbox "+strings.Repeat("x", 64))
	definition := runtimeDefinition(t, root, path, []string{"--sandbox"})
	var probeErr error
	workErr, stopErr := execution.RunSupervised(time.Now().Add(time.Minute), execution.SupervisedOptions{
		Stopper: runtimeTestStopper{},
	}, func(scope execution.PreflightScope) error {
		_, probeErr = InspectRuntime(scope, *definition.Runtime, 16)
		return probeErr
	})
	if probeErr == nil || !strings.Contains(probeErr.Error(), "help-command") || errors.Join(workErr, stopErr) == nil {
		t.Fatalf("required help overflow result=%v work=%v stop=%v, want help-command failure", probeErr, workErr, stopErr)
	}
}

func TestRuntimeCapabilityRunsReplacedInstalledExecutable(t *testing.T) {
	installed := t.TempDir()
	root := filepath.Join(t.TempDir(), "installed CLI's alias")
	if err := os.Symlink(installed, root); err != nil {
		t.Fatal(err)
	}
	path := writeRuntimeCLI(t, root, "--sandbox")
	definition := runtimeDefinition(t, root, path, []string{"--sandbox"})
	if definition.Executable == path {
		t.Fatalf("fixture did not resolve the installed path alias: %q", path)
	}
	// A compatible provider update replaces the installed file after
	// discovery. The probe runs the installed executable; no byte gate refuses.
	updated := filepath.Join(root, "provider-cli.updated")
	script := "#!/bin/sh\nset -eu\nprintf '%s\\n' \"updated:$*\" >>" + quoteRuntimePath(filepath.Join(root, "invocations")) + "\ncase \"${1-}\" in\n  --help) printf '%s\\n' '--sandbox --new-flag' ;;\n  *) exit 64 ;;\nesac\n"
	if err := os.WriteFile(updated, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(updated, path); err != nil {
		t.Fatal(err)
	}
	facts, err := runRuntimeProbe(t, definition)
	if err != nil || facts != (providerfacts.RuntimeFacts{Executable: definition.Executable}) {
		t.Fatalf("compatible update probe: facts=%+v input=%q resolved=%q err=%v", facts, path, definition.Executable, err)
	}
	if invoked := runtimeCLIInvocations(t, root); invoked != "updated:--help\n" {
		t.Fatalf("provider invocations = %q, want the installed update's help exchange", invoked)
	}
}

func TestRuntimeCapabilityDigestSeparatesContractFromExecutableIdentity(t *testing.T) {
	root := t.TempDir()
	firstPath := writeRuntimeCLI(t, root, "--sandbox --output")
	secondDirectory := t.TempDir()
	secondPath := writeRuntimeCLI(t, secondDirectory, "--sandbox --output")
	first := runtimeDefinition(t, root, firstPath, []string{"--sandbox", "--output"})
	second := runtimeDefinition(t, root, secondPath, []string{"--sandbox", "--output"})
	firstDigest, err := providerinspection.RuntimeCapabilityDigest(first)
	if err != nil {
		t.Fatal(err)
	}
	secondDigest, err := providerinspection.RuntimeCapabilityDigest(second)
	if err != nil {
		t.Fatal(err)
	}
	if firstDigest != secondDigest {
		t.Fatal("executable identity changed the capability contract digest")
	}
	changed := runtimeDefinition(t, root, secondPath, []string{"--sandbox"})
	changedDigest, err := providerinspection.RuntimeCapabilityDigest(changed)
	if err != nil {
		t.Fatal(err)
	}
	if changedDigest == firstDigest {
		t.Fatal("required flag change was omitted from the capability contract digest")
	}
}

func TestRuntimeCapabilityRejectsMissingRequiredFlag(t *testing.T) {
	root := t.TempDir()
	path := writeRuntimeCLI(t, root, "--sandbox")
	definition := runtimeDefinition(t, root, path, []string{"--sandbox", "--missing"})
	if _, err := runRuntimeProbe(t, definition); err == nil {
		t.Fatal("missing required flag was accepted")
	} else if !strings.Contains(err.Error(), "missing-required-flag---missing") {
		t.Fatalf("missing capability diagnostic = %v", err)
	}
}

func runRuntimeProbe(t *testing.T, definition providerinspection.InspectionDefinition) (providerfacts.RuntimeFacts, error) {
	t.Helper()
	var facts providerfacts.RuntimeFacts
	var probeErr error
	workErr, stopErr := execution.RunSupervised(time.Now().Add(time.Minute), execution.SupervisedOptions{
		Stopper: runtimeTestStopper{},
	}, func(scope execution.PreflightScope) error {
		facts, probeErr = InspectRuntime(scope, *definition.Runtime, definition.OutputLimit)
		return probeErr
	})
	return facts, errors.Join(workErr, stopErr)
}

func runtimeDefinition(t *testing.T, directory, path string, requiredFlags []string) providerinspection.InspectionDefinition {
	t.Helper()
	info, err := providercli.LocateCLIPath(path)
	if err != nil {
		t.Fatal(err)
	}
	definition, err := providerinspection.NewRuntimeInspectionDefinition(info, directory, []string{}, providercontract.RuntimeCapability{RequiredFlags: requiredFlags})
	if err != nil {
		t.Fatal(err)
	}
	return definition
}

// writeRuntimeCLI installs a provider fixture that answers --help, logs every
// invocation, and rejects every other command, including --version.
func writeRuntimeCLI(t *testing.T, directory, help string) string {
	t.Helper()
	if strings.ContainsAny(help, "\x00\n'") {
		t.Fatal("test CLI help contains unsupported characters")
	}
	path := filepath.Join(directory, "provider-cli")
	script := "#!/bin/sh\nset -eu\nprintf '%s\\n' \"$*\" >>" + quoteRuntimePath(filepath.Join(directory, "invocations")) + "\ncase \"${1-}\" in\n  --help) printf '%s\\n' '" + help + "' ;;\n  *) exit 64 ;;\nesac\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func runtimeCLIInvocations(t *testing.T, directory string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(directory, "invocations"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func quoteRuntimePath(path string) string {
	return "'" + strings.ReplaceAll(path, "'", "'\\''") + "'"
}
