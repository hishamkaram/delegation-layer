package testfiles

import (
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func Read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	testassert.Must(t, err)
	return b
}

func Write(t *testing.T, path string, b []byte) {
	t.Helper()
	testassert.Must(t, os.WriteFile(path, b, 0o600))
}

func RequireAbsent(t *testing.T, path string) {
	t.Helper()
	_, err := os.Lstat(path)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected absent %s: %v", path, err)
	}
}
