package callbackfault

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func UnsafeRestore(t *testing.T, store *taskdir.Store, fault string) {
	t.Helper()
	path := filepath.Join(store.Root, ".supervisor", "data", "state.json")
	var status struct {
		Tasks  map[string]map[string]json.RawMessage `json:"tasks"`
		Groups map[string]json.RawMessage            `json:"groups"`
	}
	if err := json.Unmarshal(testfile.Read(t, path), &status); err != nil {
		t.Fatal(err)
	}
	switch fault {
	case "foreign active":
		status.Tasks["7"]["label"] = json.RawMessage(`"foreign:active"`)
		status.Tasks["7"]["status"] = json.RawMessage(`{"Running":{"enqueued_at":"2026-09-13T20:00:00Z","start":"2026-09-13T20:00:01Z"}}`)
	case "duplicate ended":
		duplicate := maps.Clone(status.Tasks["7"])
		duplicate["id"] = json.RawMessage(`8`)
		status.Tasks["8"] = duplicate
	case "unresolved ended":
		label, err := json.Marshal("delegate:" + store.RootID + ":" + strings.Repeat("f", 32))
		if err != nil {
			t.Fatal(err)
		}
		status.Tasks["7"]["label"] = label
	case "malformed managed ended":
		label, err := json.Marshal("delegate:" + store.RootID + ":invalid")
		if err != nil {
			t.Fatal(err)
		}
		status.Tasks["7"]["label"] = label
	}
	data, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
