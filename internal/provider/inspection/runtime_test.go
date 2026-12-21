package inspection

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func TestNewRuntimeInspectionDefinitionPreservesByteDirectory(t *testing.T) {
	// Exercise the string boundary without creating a host-specific filename.
	directory := "/workspace/" + string([]byte{0xff})
	definition, err := NewRuntimeInspectionDefinition(
		providercli.CLIInfo{Path: "/usr/bin/provider"}, directory, []string{"LANG=C"},
		providercontract.RuntimeCapability{VersionArgs: []string{"--version"}},
	)
	if err != nil || definition.Directory != directory || definition.Runtime == nil || definition.Runtime.Directory != directory {
		t.Fatalf("byte cwd inspection changed: %+v err=%v", definition, err)
	}
	if _, err = NewRuntimeInspectionDefinition(providercli.CLIInfo{Path: "/usr/bin/provider"}, "/workspace/\x00", []string{"LANG=C"}, providercontract.RuntimeCapability{VersionArgs: []string{"--version"}}); !errors.Is(err, providercontract.ErrProfileUnavailable) {
		t.Fatal("NUL cwd accepted", err)
	}
}

func TestRuntimeVersionArgsAreCopiedAndBoundToTheCapabilityDigest(t *testing.T) {
	definition, err := NewRuntimeInspectionDefinition(providercli.CLIInfo{Path: "/usr/bin/provider", SHA256: strings.Repeat("a", 64)}, "/workspace", []string{"LANG=C"}, providercontract.RuntimeCapability{VersionArgs: []string{"version"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(definition.Runtime.VersionArgs, []string{"version"}) {
		t.Fatalf("version args=%q", definition.Runtime.VersionArgs)
	}
	changed := definition
	runtime := *definition.Runtime
	runtime.VersionArgs = []string{"--version"}
	changed.Runtime = &runtime
	oldDigest, err := RuntimeCapabilityDigest(definition)
	if err != nil {
		t.Fatal(err)
	}
	newDigest, err := RuntimeCapabilityDigest(changed)
	if err != nil {
		t.Fatal(err)
	}
	if oldDigest == newDigest {
		t.Fatal("version command drift was omitted from capability digest")
	}
}

func TestRuntimeInspectionContractDigestExcludesOnlyRuntimeIdentity(t *testing.T) {
	oldPath := filepath.Join(t.TempDir(), "provider-old")
	newPath := filepath.Join(t.TempDir(), "provider-new")
	oldSHA := taskdigest.ComputeSHA256([]byte("old"))
	newSHA := taskdigest.ComputeSHA256([]byte("new"))
	definition, err := NewRuntimeInspectionDefinition(providercli.CLIInfo{Path: oldPath, SHA256: oldSHA}, "/workspace", []string{"LANG=C"}, providercontract.RuntimeCapability{
		HelpArgs: []string{"exec"}, RequiredFlags: []string{"--json"},
	})
	if err != nil {
		t.Fatal(err)
	}
	definition.Executable = "/usr/bin/security"
	definition.ExecutableSHA256 = taskdigest.ComputeSHA256([]byte("security"))
	definition.Arguments = []string{"--read-policy"}
	definition.Project = func([]byte) (json.RawMessage, error) { return json.RawMessage(`{"ok":true}`), nil }
	definition, _, err = definition.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	changed := definition
	runtime := *definition.Runtime
	runtime.Executable = newPath
	runtime.ExecutableSHA256 = newSHA
	changed.Runtime = &runtime
	oldDigest, err := RuntimeInspectionContractDigest(definition)
	if err != nil {
		t.Fatal(err)
	}
	newDigest, err := RuntimeInspectionContractDigest(changed)
	if err != nil {
		t.Fatal(err)
	}
	if oldDigest != newDigest {
		t.Fatalf("runtime identity changed the mixed inspection contract: old=%s new=%s", oldDigest, newDigest)
	}
	changed.Arguments = []string{"--different-policy"}
	changed, _, err = changed.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	changedDigest, err := RuntimeInspectionContractDigest(changed)
	if err != nil {
		t.Fatal(err)
	}
	if changedDigest == oldDigest {
		t.Fatal("mixed native inspection contract drift was ignored")
	}
	providerMixed := definition
	providerMixed.Executable = oldPath
	providerMixed.ExecutableSHA256 = oldSHA
	providerMixed.Runtime = &RuntimeProbeDefinition{
		Executable: oldPath, ExecutableSHA256: oldSHA, Directory: definition.Directory,
		Environment: append([]string(nil), definition.Environment...), HelpArgs: []string{"exec"}, RequiredFlags: []string{"--json"},
	}
	providerMixed, _, err = providerMixed.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	providerChanged := providerMixed
	providerRuntime := *providerMixed.Runtime
	providerRuntime.Executable = newPath
	providerRuntime.ExecutableSHA256 = newSHA
	providerChanged.Runtime = &providerRuntime
	providerChanged.Executable = newPath
	providerChanged.ExecutableSHA256 = newSHA
	providerOldDigest, err := RuntimeInspectionContractDigest(providerMixed)
	if err != nil {
		t.Fatal(err)
	}
	providerNewDigest, err := RuntimeInspectionContractDigest(providerChanged)
	if err != nil {
		t.Fatal(err)
	}
	if providerOldDigest != providerNewDigest {
		t.Fatal("provider-owned executable identity changed the mixed inspection contract")
	}
}
