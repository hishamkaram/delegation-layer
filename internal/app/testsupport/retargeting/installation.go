package retargeting

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func Install(t *testing.T, files historicalpair.Files, rootID string) (string, string) {
	t.Helper()
	installation := filepath.Join(files.Directory, "selected-C")
	client, daemon := filepath.Join(installation, "pueue"), filepath.Join(installation, "pueued")
	files.Install(t, "C", client, daemon)
	status := `{"tasks":{},"groups":{"default":{"status":"Running","parallel_tasks":0},"delegation-inspection-` + rootID + `":{"status":"Running","parallel_tasks":1}}}`
	if err := os.WriteFile(files.Status, []byte(status), 0o600); err != nil {
		t.Fatal(err)
	}
	return client, daemon
}

func RemoveAccepted(t *testing.T, current *pueue.Client, client, daemon string) {
	t.Helper()
	if err := current.Close(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{client, daemon} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}
