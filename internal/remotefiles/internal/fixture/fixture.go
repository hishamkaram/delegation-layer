package fixture

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
)

func Root(t *testing.T) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	return root
}

func Entry(name, content string) manifest.Entry {
	sum := sha256.Sum256([]byte(content))
	return manifest.Entry{Path: name, Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:])}
}

func Write(t *testing.T, root *os.Root, name, content string) {
	t.Helper()
	if err := root.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
