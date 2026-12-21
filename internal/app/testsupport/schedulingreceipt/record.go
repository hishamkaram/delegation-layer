package schedulingreceipt

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func ReplaceBinding(t *testing.T, root string, binding supervisorref.SupervisorRef) {
	t.Helper()
	path := Path(root)
	data := testfile.Read(t, path)
	var record map[string]json.RawMessage
	if err := controlrecord.DecodeStrict(data, &record); err != nil {
		t.Fatal(err)
	}
	encoded, err := controlrecord.MarshalCanonical(binding)
	if err != nil {
		t.Fatal(err)
	}
	record["supervisor"] = encoded
	data, err = controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func WriteIncomplete(t *testing.T, root string, binding supervisorref.SupervisorRef) {
	t.Helper()
	// Frozen historical receipt DATA, never derived from a program.
	data, err := controlrecord.MarshalCanonical(map[string]any{
		"schema_version": task.SchemaVersion,
		"revision":       "unlimited-v2",
		"supervisor": map[string]string{
			"executable": binding.DaemonExecutable,
			"sha256":     strings.Repeat("a", 64),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(Path(root), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func DropCapability(t *testing.T, root string) {
	t.Helper()
	path := Path(root)
	data := testfile.Read(t, path)
	var record map[string]json.RawMessage
	if err := controlrecord.DecodeStrict(data, &record); err != nil {
		t.Fatal(err)
	}
	revision, err := json.Marshal("unlimited-v3")
	if err != nil {
		t.Fatal(err)
	}
	record["revision"] = revision
	delete(record, "staged_launch")
	data, err = controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func Path(root string) string {
	return filepath.Join(root, ".supervisor", "ordinary-scheduling.json")
}
