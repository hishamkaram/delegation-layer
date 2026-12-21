package continuationview_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	taskofferread "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/offerread"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func TestTimeoutContinuationSurfacesInvalidProviderIdentity(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, true)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	if err := os.WriteFile(filepath.Join(td.Dir, "provider.ref.json"), []byte("malformed"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	records := []taskfacts.StopRecord{{Request: &stoprecord.StopRequestRecord{Cause: "budget"}, Observation: &stoprecord.StopObservedRecord{Terminated: true}}}
	if _, err = taskofferread.ObserveTimeoutContinuationWithRecords(store.Root, td, req, meta, records, nativecatalog.New()); err == nil {
		t.Fatal("invalid provider identity was hidden")
	}
}

func TestTimeoutContinuationFromTaskSurfacesMalformedStopEvidence(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, true)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	stopDir := filepath.Join(td.Dir, "stop")
	if err := os.MkdirAll(stopDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stopDir, "bad.request.json"), []byte("malformed"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = taskofferread.ObserveTimeoutContinuation(store.Root, td, req, meta, nativecatalog.New()); err == nil {
		t.Fatal("malformed timeout evidence was hidden")
	}
}
