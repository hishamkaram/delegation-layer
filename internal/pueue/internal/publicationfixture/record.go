package publicationfixture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
)

func AssertPublishedRecord(t *testing.T, base string) {
	t.Helper()
	if recordfile.StagePrefix != ".private-record-" {
		t.Fatalf("private record stage prefix changed: %q", recordfile.StagePrefix)
	}
	const payload = "exact private record bytes\x00\xff"
	destination := filepath.Join(base, "compatibility.json")
	if err := recordfile.Publish(base, destination, []byte(payload)); err != nil {
		t.Fatal(err)
	}
	published, err := os.ReadFile(destination)
	if err != nil || string(published) != payload {
		t.Fatalf("private record bytes changed: data=%q err=%v", published, err)
	}
	fixturefiles.AssertMode(t, destination, 0o600)
	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), recordfile.StagePrefix) {
			t.Fatalf("committed private record left stage %q", entry.Name())
		}
	}
}
