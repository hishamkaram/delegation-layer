package inspection

import (
	"encoding/json"
	"errors"
	"testing"

	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

func TestProviderExecutableClassifiesInstalledRolesWithoutDigests(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		executable string
		native     bool
		provider   bool
		refused    bool
	}{
		{name: "provider runtime", executable: "/usr/bin/provider", provider: true},
		{name: "provider native projection", executable: "/usr/bin/provider", native: true, provider: true},
		{name: "installed native helper", executable: "/usr/bin/security", native: true},
		{name: "runtime-only helper conflict", executable: "/usr/bin/security", refused: true},
		{name: "relative helper refused", executable: "security", native: true, refused: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			definition, err := NewRuntimeInspectionDefinition(providercli.CLIInfo{Path: "/usr/bin/provider"}, "/workspace", []string{"LANG=C"}, providercontract.RuntimeCapability{HelpArgs: []string{"exec"}})
			if err != nil {
				t.Fatal(err)
			}
			definition.Executable = testCase.executable
			if testCase.native {
				definition.Arguments = []string{"--native"}
				definition.Project = func([]byte) (json.RawMessage, error) { return json.RawMessage(`{"ok":true}`), nil }
			}
			if definition.ProviderExecutable() != testCase.provider {
				t.Fatalf("installed executable %q provider role=%t, want %t", definition.Executable, definition.ProviderExecutable(), testCase.provider)
			}
			if testCase.refused {
				_, _, err = definition.Snapshot()
				if !errors.Is(err, providercontract.ErrProfileUnavailable) {
					t.Fatalf("invalid installed role error=%v, want %v", err, providercontract.ErrProfileUnavailable)
				}
				return
			}
			assertInstalledRoleSnapshot(t, definition, testCase.provider)
		})
	}
}

func assertInstalledRoleSnapshot(t *testing.T, definition InspectionDefinition, wantProvider bool) {
	t.Helper()
	snapshot, _, err := definition.Snapshot()
	if err != nil {
		t.Fatalf("installed role without executable digest was refused: %v", err)
	}
	if snapshot.Executable != definition.Executable || snapshot.ExecutableSHA256 != "" || snapshot.Runtime == nil ||
		snapshot.Runtime.Executable != "/usr/bin/provider" || snapshot.Runtime.ExecutableSHA256 != "" || snapshot.ProviderExecutable() != wantProvider {
		t.Fatalf("snapshot changed installed role metadata: %+v", snapshot)
	}
}
