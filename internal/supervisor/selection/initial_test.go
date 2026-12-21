package selection

import (
	"errors"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
)

func TestInitialConfigPrefersExplicitConfigOverSelectedScope(t *testing.T) {
	t.Setenv("DELEGATE_PUEUE_CONFIG", "/ambient/pueue.yml")
	tests := []struct {
		name      string
		selection supervisorconfig.AdmissionSelection
		want      string
		err       error
	}{
		{name: "explicit wins", selection: supervisorconfig.AdmissionSelection{ConfigPath: "/explicit/pueue.yml", EnvironmentConfigPath: "/scope/pueue.yml"}, want: "/explicit/pueue.yml"},
		{name: "scope fallback", selection: supervisorconfig.AdmissionSelection{EnvironmentConfigPath: "/scope/pueue.yml"}, want: "/scope/pueue.yml"},
		{name: "ambient ignored", selection: supervisorconfig.AdmissionSelection{}, want: ""},
		{name: "relative scope refused", selection: supervisorconfig.AdmissionSelection{EnvironmentConfigPath: "relative/pueue.yml"}, err: queueprotocol.ErrConfiguration},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := ResolveInitialConfig(test.selection)
			if !errors.Is(err, test.err) || got != test.want {
				t.Fatalf("ResolveInitialConfig = %q/%v, want %q/%v", got, err, test.want, test.err)
			}
		})
	}
}
