package restartfixture

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restartrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

func ImmutableFiles(t *testing.T, root string) map[string][]byte {
	t.Helper()
	paths := []string{filepath.Join(root, "root.json"), supervisorroot.ConfigPath(root), identityrecord.BindingPath(root), identityrecord.DaemonPath(filepath.Join(root, privatepath.SupervisorDirectory))}
	result := make(map[string][]byte, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		result[path] = data
	}
	return result
}

func Context(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*testsupport.NativeObservationTimeout)
	t.Cleanup(cancel)
	return ctx
}

func Witnesses(t *testing.T, root string) []restartrecord.Retirement {
	t.Helper()
	stored, found, err := bootstraprecord.Read(root)
	if err != nil || !found || stored.RuntimeRestart == nil {
		t.Fatalf("retained restart unavailable: found=%t err=%v", found, err)
	}
	return stored.RuntimeRestart.RetiredSuccessors
}
