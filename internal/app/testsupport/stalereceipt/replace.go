package stalereceipt

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Replace(t *testing.T, root string) {
	t.Helper()
	path := filepath.Join(root, ".supervisor", "ordinary-scheduling.json")
	data := testfile.Read(t, path)
	var record map[string]json.RawMessage
	if err := controlrecord.DecodeStrict(data, &record); err != nil {
		t.Fatal(err)
	}
	var supervisor supervisorref.SupervisorRef
	if err := controlrecord.DecodeStrict(record["supervisor"], &supervisor); err != nil {
		t.Fatal(err)
	}
	supervisor.DaemonExecutable = filepath.Join(filepath.Dir(supervisor.DaemonExecutable), "previous-pueued")
	if err := supervisorref.ValidateFreshSupervisorRef(supervisor); err != nil {
		t.Fatal(err)
	}
	var err error
	record["supervisor"], err = controlrecord.MarshalCanonical(supervisor)
	if err != nil {
		t.Fatal(err)
	}
	data, err = controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
