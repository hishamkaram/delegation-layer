package recordfault_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/privatefile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

// A barrier that meets unsafe metadata beside another failure, such as its
// own sync, keeps that failure and reduces only the refusal.
func TestBarrierFaultReducesAJoinedMetadataRefusal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "record.json")
	testassert.Must(t, os.WriteFile(path, nil, 0o644))
	testassert.Must(t, os.Chmod(path, 0o644))
	file, err := os.Open(path)
	testassert.Must(t, err)
	refusal := privatefile.Validate(file, false)
	testassert.Must(t, file.Close())
	if !errors.Is(refusal, task.ErrEvidenceFault) {
		t.Fatalf("unsafe file = %v, want an evidence fault", refusal)
	}
	syncFailure := errors.New("sync failed")
	reduced := recordfault.Barrier("reopen", errors.Join(errors.Join(syncFailure, refusal), nil))
	var metadata *privatefile.MetadataError
	if errors.Is(reduced, task.ErrEvidenceFault) || !errors.Is(reduced, syncFailure) || !errors.As(reduced, &metadata) {
		t.Fatalf("barrier fault = %v; want the sync failure and the metadata diagnostic without an evidence fault", reduced)
	}
}
