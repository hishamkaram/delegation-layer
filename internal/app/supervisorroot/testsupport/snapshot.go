package testsupport

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

func RequireUnavailable(t *testing.T, response controlresponse.Envelope, action string) {
	t.Helper()
	control := response.SupervisorControl
	if control == nil {
		t.Fatalf("unavailable root omitted supervisor projection: %+v", response)
	}
	if response.Error == "" || control.Action != action || control.State != "unavailable" || control.LegacyReachability != "unknown" || control.ActiveWork != "unknown" || control.NextAction != "stop_and_report" {
		t.Fatalf("damaged root did not retain unavailable/stop_and_report: %+v", response)
	}
}

type supervisorProjectionEntry struct {
	mode fs.FileMode
	data string
}

func Snapshot(t *testing.T, root string) map[string]supervisorProjectionEntry {
	t.Helper()
	entries := make(map[string]supervisorProjectionEntry)
	if _, err := os.Lstat(root); os.IsNotExist(err) {
		return entries
	} else if err != nil {
		t.Fatal(err)
	}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		value := supervisorProjectionEntry{mode: info.Mode()}
		if !entry.IsDir() {
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			value.data = string(data)
		}
		entries[path] = value
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func RequireUnchanged(t *testing.T, root string, before map[string]supervisorProjectionEntry) {
	t.Helper()
	if after := Snapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatal("supervisor projection changed persisted root entries, permissions or bytes")
	}
}
