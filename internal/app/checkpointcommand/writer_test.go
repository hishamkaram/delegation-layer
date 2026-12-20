package checkpointcommand_test

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestCheckpointPublicWriterFailureExitsOne(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	for _, argv := range [][]string{
		{"--root", store.Root, "checkpoint", "list", "--json"},
		{"--root", store.Root, "checkpoint", "list"},
	} {
		var stdout, stderr bytes.Buffer
		if code := app.Run(argv, &stdout, &stderr, app.Dependencies{}); code != 0 {
			t.Fatalf("%v = exit %d, stderr %q", argv, code, stderr.String())
		}
		if code := app.Run(argv, failingCheckpointWriter{}, &stderr, app.Dependencies{}); code != 1 {
			t.Fatalf("%v with a failed writer = exit %d", argv, code)
		}
	}
}

type failingCheckpointWriter struct{}

func (failingCheckpointWriter) Write([]byte) (int, error) {
	return 0, errors.New("injected checkpoint fault")
}
