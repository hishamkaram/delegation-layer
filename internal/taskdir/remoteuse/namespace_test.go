package remoteuse_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestRemoteUseRejectsUnboundNamespaceAndPreservesUnmanagedCwd(t *testing.T) {
	owner := storefixture.Open(t, taskdir.InitStore)
	consumer := storefixture.Open(t, taskdir.InitStore)
	req, _, _ := taskfixture.Input(t, consumer.RootID)
	req.CanonicalCwd = filepath.Join(filepath.Dir(owner.Root), ".state.remote-data", owner.RootID, strings.Repeat("a", 32), "inputs", "workspace")
	if use, err := consumer.BeginRemoteDataUse(t.Context(), *req); err == nil || use != nil {
		t.Fatal("unbound owner adopted")
	}
	req.CanonicalCwd = t.TempDir()
	use, err := consumer.BeginRemoteDataUse(t.Context(), *req)
	testassert.Must(t, err)
	if use != nil {
		t.Fatal("unmanaged cwd got a use")
	}
}
