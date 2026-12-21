package testfile

import (
	"bytes"
	"os"
	"testing"
)

func Read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func Require(t *testing.T, path string, want []byte) {
	t.Helper()
	if got := Read(t, path); !bytes.Equal(got, want) {
		t.Fatalf("supervisor file changed: path=%s got=%q want=%q", path, got, want)
	}
}
