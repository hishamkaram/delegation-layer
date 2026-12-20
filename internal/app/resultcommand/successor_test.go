package resultcommand_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
)

func TestOrdinaryResultReadRefusesContextOnlySuccessor(t *testing.T) {
	guarded := connectorfixture.Path(t, nil)
	original, meta, err := guarded.Task.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request := *original
	request.TaskID, request.Origin = strings.Repeat("f", 32), nil
	proposed := *meta
	proposed.TaskID = request.TaskID
	directory, err := guarded.Store.CreateTaskContext(t.Context(), request.TaskID, &request, []byte("brief"), &proposed)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := directory.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	outcome := connectorfixture.Commit(t, directory, "context-only result")
	descriptor := filepath.Join(t.TempDir(), "descriptor.json")
	data, err := controlrecord.MarshalCanonical(outcome.Payload)
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, descriptor, data)
	response, code := ordinaryResultPublic(t, guarded.Store.Root, request.TaskID, descriptor)
	if code != 2 || response.ResultRange != nil || response.Connector != nil {
		t.Fatalf("context-only task downgraded: code=%d response=%+v", code, response)
	}
}
