package storage_test

import (
	"errors"
	"io/fs"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/internal/testsupport/statefixture"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/internal/sqlitestore"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/storage"
)

func TestOpenNeverCreatesTheDatabase(t *testing.T) {
	store := statefixture.New(t)
	if _, err := storage.Open(statefixture.Context(t), store); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("open before migration err=%v, want fs.ErrNotExist", err)
	}
	if _, err := os.Lstat(sqlitestore.Directory(store.Root)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("open created the scheduler directory: %v", err)
	}
	if _, err := storage.Open(statefixture.Context(t), nil); err == nil {
		t.Fatal("open accepted a nil state store")
	}
}
