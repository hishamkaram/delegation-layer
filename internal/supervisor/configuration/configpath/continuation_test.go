package configpath

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestContinuationConfigEnvironmentSuppressesPrivatePredecessor(t *testing.T) {
	root := fixturepaths.CanonicalTempDir(t)
	private := supervisorroot.ConfigPath(root)
	scope := []string{environmentConfigKey + "=/first/pueue.yml", environmentConfigKey + "=/second/pueue.yml"}
	if got := EnvironmentConfigPath(scope); got != "/first/pueue.yml" {
		t.Fatalf("first scope entry did not win: %q", got)
	}
	if got := EnvironmentConfigPath([]string{"PATH=/bin"}); got != "" {
		t.Fatalf("absent scope config = %q", got)
	}
	if got := EnvironmentConfigPath([]string{environmentConfigKey, environmentConfigKey + "=", environmentConfigKey + "=/later/pueue.yml"}); got != "" {
		t.Fatalf("empty first scope config did not win over a later entry: %q", got)
	}
	t.Setenv(environmentConfigKey, "/ambient/pueue.yml")
	if got := EnvironmentConfigPath(nil); got != "" {
		t.Fatalf("nil scope config read the process environment: %q", got)
	}
	privatePredecessor := taskmeta.MetaRecord{SupervisorConfig: supervisorref.SupervisorRef{ConfigPath: private}}
	if got := ContinuationConfigEnvironment(root, privatePredecessor, scope); got != "" {
		t.Fatalf("private predecessor inherited external config %q", got)
	}
	externalPredecessor := taskmeta.MetaRecord{SupervisorConfig: supervisorref.SupervisorRef{ConfigPath: "/external/pueue.yml"}}
	if got := ContinuationConfigEnvironment(root, externalPredecessor, scope); got != "/first/pueue.yml" {
		t.Fatalf("external predecessor config = %q", got)
	}
}
