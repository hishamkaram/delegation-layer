package rebootidentity

import (
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/providerref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Mismatch writes a schema-valid identity for another
// conversation, which the requested PriorSession must reject.
func Mismatch(t *testing.T, td *taskdir.TaskDir, req *taskspec.TaskRecord) {
	t.Helper()
	_, _, spec, metaHash, err := td.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	record := providerref.ProviderRefRecord{SchemaVersion: task.SchemaVersion, RootID: req.RootID, TaskID: req.TaskID, SpecSHA256: spec, MetaSHA256: metaHash, Provider: req.Provider, ConversationID: "another-conversation", ObservedAt: "2026-09-14T00:00:00Z"}
	if err = providerref.ValidateProviderRefRecord(&record); err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, filepath.Join(td.Dir, "provider.ref.json"), data)
}
