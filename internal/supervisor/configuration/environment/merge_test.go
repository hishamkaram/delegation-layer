package environment_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorenv "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/environment"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestSupervisorOptionsForMetaPreservesSavedEnvironment(t *testing.T) {
	base := pueue.Options{Environment: []string{"HOME=/base", "PATH=/base/bin"}}
	meta := taskmeta.MetaRecord{Environment: []string{"HOME=/task", "CODEX_HOME=/task/.codex"}}
	options := supervisorenv.OptionsWithEnvironment(base, meta.Environment)
	if !strings.Contains(strings.Join(options.Environment, "\x00"), "HOME=/task") || !strings.Contains(strings.Join(options.Environment, "\x00"), "CODEX_HOME=/task/.codex") {
		t.Fatalf("saved task environment was not carried to supervisor operations: %v", options.Environment)
	}
}

func TestSupervisorOptionsKeepControlConfigWhenProviderIsolatesXDG(t *testing.T) {
	base := pueue.Options{Environment: []string{"HOME=/base", "XDG_CONFIG_HOME=/base/.config"}}
	meta := taskmeta.MetaRecord{Environment: []string{"HOME=/task", "XDG_CONFIG_HOME=/task/.config"}}
	options := supervisorenv.OptionsWithEnvironment(base, meta.Environment)
	joined := strings.Join(options.Environment, "\x00")
	if !strings.Contains(joined, "XDG_CONFIG_HOME=/base/.config") || strings.Contains(joined, "XDG_CONFIG_HOME=/task/.config") {
		t.Fatalf("provider XDG config replaced supervisor control config: %v", options.Environment)
	}
}
