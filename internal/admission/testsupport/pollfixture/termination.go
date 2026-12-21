package pollfixture

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func RewriteTerminationTime(t *testing.T, store *taskdir.Store, operation *inspectionop.Operation, observedAt time.Time) {
	t.Helper()
	path := filepath.Join(store.Root, "inspections", operation.Request().TaskID, "lifetime-termination.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record lifetimerecord.LifetimeTerminationRecord
	if err = controlrecord.DecodeStrict(data, &record); err != nil {
		t.Fatal(err)
	}
	record.ObservedAt = observedAt.UTC().Format(time.RFC3339Nano)
	data, err = controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
