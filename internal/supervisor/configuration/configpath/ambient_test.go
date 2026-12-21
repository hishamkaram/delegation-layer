package configpath_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/configpath"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestContinuationSuppressesPrivateSupervisorConfigWithoutAmbientMutation(t *testing.T) {
	root := filepath.Clean(t.TempDir())
	selected := []string{"HOME=/task", "PATH=/task/bin", "DELEGATE_PUEUE_CONFIG=/saved/ambient.yml"}
	t.Setenv("DELEGATE_PUEUE_CONFIG", "/ambient/pueue.yml")
	private := taskmeta.MetaRecord{Environment: selected, SupervisorConfig: supervisorref.SupervisorRef{ConfigPath: supervisorroot.ConfigPath(root)}}
	if got := configpath.ContinuationConfigEnvironment(root, private, selected); got != "" {
		t.Fatalf("private continuation retained supervisor config %q", got)
	}
	external := taskmeta.MetaRecord{Environment: selected, SupervisorConfig: supervisorref.SupervisorRef{ConfigPath: "/external/pueue.yml"}}
	if got := configpath.ContinuationConfigEnvironment(root, external, selected); got != "/saved/ambient.yml" {
		t.Fatalf("external continuation read supervisor config %q, want the selected scope", got)
	}
	if got := os.Getenv("DELEGATE_PUEUE_CONFIG"); got != "/ambient/pueue.yml" {
		t.Fatalf("continuation changed the process supervisor config to %q", got)
	}
}
