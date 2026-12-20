package testsupport

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Wake is the durable wake an observer may advance.
type Wake struct {
	Requested     uint64 `json:"requested"`
	Attempted     uint64 `json:"attempted"`
	FullRequested uint64 `json:"full_requested"`
}

// Read reads the private wake journal; an absent journal is
// the zero wake.
func Read(t *testing.T, root string) Wake {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, ".supervisor", "queue-maintenance.json"))
	if errors.Is(err, os.ErrNotExist) {
		return Wake{}
	}
	if err != nil {
		t.Fatal(err)
	}
	var wake Wake
	if err = json.Unmarshal(data, &wake); err != nil {
		t.Fatal(err)
	}
	return wake
}

// RequireFull requires one new runnable full generation.
func RequireFull(t *testing.T, root string, before Wake) {
	t.Helper()
	after := Read(t, root)
	if after.Requested != before.Requested+1 || after.FullRequested != after.Requested || after.Requested <= after.Attempted {
		t.Fatalf("maintenance wake = %+v after %+v, want one new runnable full generation", after, before)
	}
}

func RequireUnchanged(t *testing.T, root string, before Wake, observer string) {
	t.Helper()
	if after := Read(t, root); after != before {
		t.Fatalf("%s requested maintenance: %+v, want %+v", observer, after, before)
	}
}

// MakeBase creates the private base a private root always has.
func MakeBase(t *testing.T, root string) {
	t.Helper()
	if err := os.Mkdir(filepath.Join(root, ".supervisor"), 0o700); err != nil {
		t.Fatal(err)
	}
}
