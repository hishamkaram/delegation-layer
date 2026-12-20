package remotepressure

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The first admitting frame encounters matching durable fragments. The
// origin has no send marker yet. Later attempts can only reconcile.
func (d *Destination) SeedPartial(t *testing.T, predecessor *taskspec.TaskRecord, meta metarecord.MetaRecord) (*taskdir.TaskDir, string) {
	t.Helper()
	d.Intent.RemoteCwd = predecessor.CanonicalCwd
	d.Intent.Provider, d.Intent.Config = predecessor.Provider, predecessor.RequestedConfig
	digest, err := intentrecord.Digest(d.Intent)
	if err != nil {
		t.Fatal(err)
	}
	d.digest = digest
	request := *predecessor
	request.RootID, request.TaskID = d.Store.RootID, d.Intent.TaskID
	request.BriefLength, request.BriefSHA256 = d.Intent.Brief.Length, d.Intent.Brief.SHA256
	request.Remote = &taskremote.RemoteBinding{OriginRootID: d.Intent.OriginRootID, IntentSHA256: digest}
	meta.RootID, meta.TaskID, meta.SpecSHA256 = request.RootID, request.TaskID, ""
	td, err := d.Store.CreateTask(request.TaskID, &request, d.brief, &meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = os.Remove(filepath.Join(td.Dir, "meta.json")); err != nil {
		t.Fatal(err)
	}
	return td, digest
}
