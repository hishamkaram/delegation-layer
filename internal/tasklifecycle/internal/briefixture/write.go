package briefixture

import (
	"os"
	"testing"
)

func Write(t *testing.T, path string, brief []byte) {
	t.Helper()
	if err := os.WriteFile(path, brief, 0o600); err != nil {
		t.Fatal(err)
	}
}
