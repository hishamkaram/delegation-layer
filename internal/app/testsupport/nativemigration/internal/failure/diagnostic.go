package failure

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	supervisorfixturepair "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/pair"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Effects(t *testing.T, store *taskdir.Store, base string, before map[string]supervisorfixturepair.PairFaultFile, starts int, owner *componentfixture.Owner) {
	t.Helper()
	after := supervisorfixturepair.CapturePairFaultWitness(t, base)
	for name, value := range before {
		if after[name] != value {
			t.Logf("migration changed canonical record %s", name)
		}
	}
	head, migrated, err := inspectiongroup.ReadGroupHead(t.Context(), store)
	t.Logf("post-callback group migrated=%t read_error=%v config_digest=%s; native_starts_before=%d after=%d", migrated, err, head.Supervisor.ConfigDigest, starts, len(owner.DaemonWaits()))
}

func ErrorGraph(t *testing.T, cause error) {
	t.Helper()
	count := 0
	prooferr.AnyErrorNode(cause, func(node error) bool {
		if count >= 32 {
			return true
		}
		t.Logf("direct migration error node[%d] type=%T cause=%.2048s", count, node, node.Error())
		count++
		return false
	})
}
