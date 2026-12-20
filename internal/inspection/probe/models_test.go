package probe

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/probe/internal/probefault"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
)

// locateTestShell resolves the host shell once from the caller's environment.
// Production lookup never reads the process environment; only this fixture
// does, to find a shell for deterministic tests.
func locateTestShell(t *testing.T) providercli.CLIInfo {
	t.Helper()
	info, err := providercli.LocateCLI("sh", os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func testModelDefinition(t *testing.T, outputLimit int64) providerinspection.InspectionDefinition {
	t.Helper()
	info := locateTestShell(t)
	return providerinspection.InspectionDefinition{
		Executable: info.Path,
		Directory:  "/workspace", Environment: []string{}, OutputLimit: outputLimit,
	}
}

func TestModelCaptureRetainsFailureForSanitizedProjection(t *testing.T) {
	var captured modelCommandResult
	var starts int
	workErr, stopErr := execution.RunSupervised(time.Now().Add(time.Minute), execution.SupervisedOptions{Stopper: runtimeTestStopper{}}, func(scope execution.PreflightScope) error {
		definition := testModelDefinition(t, 128)
		hooks := nativeHooks{
			start: func(cmd *exec.Cmd) error {
				starts++
				if cmd.Stdin != nil {
					t.Error("listing got an input prompt")
				}
				if _, err := io.WriteString(cmd.Stdout, "models unavailable\n"); err != nil {
					return err
				}
				_, err := io.WriteString(cmd.Stderr, "authentication required\n")
				return err
			},
			wait: func(*exec.Cmd) error { return errors.New("native exit") },
		}
		var err error
		captured, err = runModelCommand(scope, definition, []string{"models"}, nil, hooks)
		return err
	})
	if workErr != nil || stopErr != nil || starts != 1 || captured.success || string(captured.stderr) != "authentication required\n" {
		t.Fatalf("capture lost native failure: %+v %v %v starts=%d", captured, workErr, stopErr, starts)
	}
}

func TestModelCaptureStartFailureJoinsStreams(t *testing.T) {
	workErr, stopErr := execution.RunSupervised(time.Now().Add(time.Minute), execution.SupervisedOptions{Stopper: runtimeTestStopper{}}, func(scope execution.PreflightScope) error {
		_, err := runModelCommand(scope, testModelDefinition(t, 64), nil, nil, nativeHooks{start: func(*exec.Cmd) error { return errors.New("secret start failure") }})
		return err
	})
	if !errors.Is(workErr, probefault.ErrNative) || stopErr != nil {
		t.Fatalf("unexpected result %v %v", workErr, stopErr)
	}
}

// TestModelCommandRunsInstalledExecutableAfterPathReplacement replaces the
// retired private-copy guarantee: the command runs the installed file present
// at Start, with no copy of the bytes observed earlier.
func TestModelCommandRunsInstalledExecutableAfterPathReplacement(t *testing.T) {
	root := t.TempDir()
	original := filepath.Join(root, "provider")
	replacement := filepath.Join(root, "replacement")
	for path, output := range map[string]string{original: "original", replacement: "replacement"} {
		script := "#!/bin/sh\nprintf '%s\\n' '" + output + "'\n"
		if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	info, err := providercli.LocateCLIPath(original)
	if err != nil {
		t.Fatal(err)
	}
	definition := providerinspection.InspectionDefinition{
		Executable: info.Path,
		Directory:  root, Environment: []string{}, OutputLimit: 128,
	}
	var captured modelCommandResult
	workErr, stopErr := execution.RunSupervised(time.Now().Add(time.Minute), execution.SupervisedOptions{Stopper: runtimeTestStopper{}}, func(scope execution.PreflightScope) error {
		captured, err = runModelCommand(scope, definition, nil, nil, nativeHooks{
			start: func(cmd *exec.Cmd) error {
				if renameErr := os.Rename(replacement, original); renameErr != nil {
					return renameErr
				}
				return cmd.Start()
			},
			wait: func(cmd *exec.Cmd) error { return cmd.Wait() },
		})
		return err
	})
	if workErr != nil || stopErr != nil || !captured.success || string(captured.stdout) != "replacement\n" {
		t.Fatalf("launch did not run the installed file: result=%+v work=%v stop=%v", captured, workErr, stopErr)
	}
}

func TestModelCommandPreservesVerifiedScriptPath(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "provider-cli")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf '%s\\n' \"$0\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	definition := runtimeDefinition(t, root, path, nil)
	var captured modelCommandResult
	workErr, stopErr := execution.RunSupervised(time.Now().Add(time.Minute), execution.SupervisedOptions{Stopper: runtimeTestStopper{}}, func(scope execution.PreflightScope) error {
		var err error
		captured, err = runModelCommand(scope, definition, nil, nil, nativeHooks{start: func(cmd *exec.Cmd) error { return cmd.Start() }, wait: func(cmd *exec.Cmd) error { return cmd.Wait() }})
		return err
	})
	if workErr != nil || stopErr != nil || !captured.success || string(captured.stdout) != definition.Executable+"\n" {
		t.Fatalf("verified script path was not preserved: result=%+v work=%v stop=%v", captured, workErr, stopErr)
	}
}

func TestModelCommandPreservesVerifiedNodeScriptPath(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is unavailable")
	}
	root := t.TempDir()
	path := filepath.Join(root, "provider-cli")
	if err := os.WriteFile(path, []byte("#!/usr/bin/env node\nconsole.log(process.argv[1])\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	definition := runtimeDefinition(t, root, path, nil)
	// The selected environment is the only interpreter search path.
	definition.Environment = []string{"PATH=" + filepath.Dir(node)}
	var captured modelCommandResult
	workErr, stopErr := execution.RunSupervised(time.Now().Add(time.Minute), execution.SupervisedOptions{Stopper: runtimeTestStopper{}}, func(scope execution.PreflightScope) error {
		var err error
		captured, err = runModelCommand(scope, definition, nil, nil, nativeHooks{start: func(cmd *exec.Cmd) error { return cmd.Start() }, wait: func(cmd *exec.Cmd) error { return cmd.Wait() }})
		return err
	})
	if workErr != nil || stopErr != nil || !captured.success || string(captured.stdout) != definition.Executable+"\n" {
		t.Fatalf("verified Node script path was not preserved: node=%s result=%+v work=%v stop=%v", node, captured, workErr, stopErr)
	}
}

func TestModelDiscoveryVerifiesCapabilityBeforeListing(t *testing.T) {
	directory := t.TempDir()
	marker := filepath.Join(directory, "listed")
	path := filepath.Join(directory, "provider-cli")
	script := "#!/bin/sh\nset -eu\ncase \"${1-}\" in\n  --version) printf 'provider 1.0\\n' ;;\n  --help) printf 'usage without discovery flag\\n' ;;\n  --list-models) printf listed > \"" + marker + "\" ;;\n  *) exit 64 ;;\nesac\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	definition := runtimeDefinition(t, directory, path, nil)
	definition.Runtime = nil
	definition.Revision = providercontract.ModelsRevision
	definition.Models = &providermodels.ModelDiscoveryDefinition{
		Arguments:  []string{"--list-models"},
		Source:     "fixture",
		Capability: providercontract.RuntimeCapability{RequiredFlags: []string{"--list-models"}},
		Project: func([]byte, []byte, []byte, bool) (providermodels.ModelCatalog, error) {
			t.Fatal("discovery command ran after capability rejection")
			return providermodels.ModelCatalog{}, nil
		},
	}
	workErr, stopErr := execution.RunSupervised(time.Now().Add(time.Minute), execution.SupervisedOptions{Stopper: runtimeTestStopper{}}, func(scope execution.PreflightScope) error {
		_, err := inspectModels(scope, definition)
		return err
	})
	if workErr == nil || stopErr != nil {
		t.Fatalf("unsupported discovery capability was accepted: work=%v stop=%v", workErr, stopErr)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("discovery command ran before capability rejection: %v", err)
	}
}

// TestModelDiscoveryRunsUpdatedExecutableBetweenCommands replaces the retired
// byte-identity rejection: a provider update between the help and model
// commands is the user's installation, so discovery runs the installed bytes.
func TestModelDiscoveryRunsUpdatedExecutableBetweenCommands(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "provider-cli")
	script := "#!/bin/sh\nset -eu\ncase \"${1-}\" in\n  --help) printf '\\n# changed\\n' >> \"$0\"; printf 'help\\n' ;;\n  models) printf updated > updated-model-launch ;;\n  *) exit 64 ;;\nesac\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	definition := runtimeDefinition(t, directory, path, nil)
	definition.Runtime = nil
	definition.Revision = providercontract.ModelsRevision
	projected := false
	definition.Models = &providermodels.ModelDiscoveryDefinition{Arguments: []string{"models"}, Source: "fixture", Project: func([]byte, []byte, []byte, bool) (providermodels.ModelCatalog, error) {
		projected = true
		return providermodels.ModelCatalog{}, errors.New("fixture lists no models")
	}}
	workErr, stopErr := execution.RunSupervised(time.Now().Add(time.Minute), execution.SupervisedOptions{Stopper: runtimeTestStopper{}}, func(scope execution.PreflightScope) error {
		_, err := inspectModels(scope, definition)
		return err
	})
	if workErr != nil || stopErr != nil || !projected {
		t.Fatalf("updated provider was refused: work=%v stop=%v projected=%v", workErr, stopErr, projected)
	}
	if _, err := os.Stat(filepath.Join(directory, "updated-model-launch")); err != nil {
		t.Fatalf("updated provider was not executed: %v", err)
	}
}

func TestModelDiscoveryLaunchesEveryCommandWithTheSelectedEmptyEnvironment(t *testing.T) {
	const markerName = "DELEGATE_TEST_INHERITED_MARKER"
	t.Setenv(markerName, "host-marker")
	hostBefore := os.Environ()
	directory, err := os.MkdirTemp("", "dl-mdl-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if removeErr := os.RemoveAll(directory); removeErr != nil {
			t.Error(removeErr)
		}
	})
	if directory, err = filepath.EvalSymlinks(directory); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(directory, "observed")
	path := filepath.Join(directory, "provider-cli")
	script := "#!/bin/sh\nset -eu\nprintf '%s:%s\\n' \"$1\" \"${" + markerName + "-unset}\" >> \"" + log + "\"\n" +
		"case \"$1\" in\n  --help) printf '%s\\n' '--list-models' ;;\n  --list-models) ;;\n  *) exit 64 ;;\nesac\n"
	if err = os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	definition := runtimeDefinition(t, directory, path, nil)
	definition.Runtime = nil
	definition.Revision = providercontract.ModelsRevision
	definition.Models = &providermodels.ModelDiscoveryDefinition{
		Arguments:  []string{"--list-models"},
		Source:     "fixture",
		Capability: providercontract.RuntimeCapability{RequiredFlags: []string{"--list-models"}},
		Project: func([]byte, []byte, []byte, bool) (providermodels.ModelCatalog, error) {
			return providermodels.ModelCatalog{}, errors.New("fixture lists no models")
		},
	}
	workErr, stopErr := execution.RunSupervised(time.Now().Add(time.Minute), execution.SupervisedOptions{Stopper: runtimeTestStopper{}}, func(scope execution.PreflightScope) error {
		_, inspectErr := inspectModels(scope, definition)
		return inspectErr
	})
	if workErr != nil || stopErr != nil {
		t.Fatalf("model discovery failed: work=%v stop=%v", workErr, stopErr)
	}
	observed, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if want := "--help:unset\n--list-models:unset\n"; string(observed) != want {
		t.Fatalf("commands observed %q, want %q", observed, want)
	}
	if os.Getenv(markerName) != "host-marker" || strings.Join(hostBefore, "\x00") != strings.Join(os.Environ(), "\x00") {
		t.Fatal("model discovery changed the host environment")
	}
}
