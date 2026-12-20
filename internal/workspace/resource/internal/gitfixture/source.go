package gitfixture

import (
	"path/filepath"
	"strings"
	"testing"

	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
)

func Source(t *testing.T) gitrepocontract.Source {
	t.Helper()
	root := filepath.Join(t.TempDir(), "source")
	return gitrepocontract.Source{
		Root: root, CommonDir: filepath.Join(root, ".git"), GitDir: filepath.Join(root, ".git"), RelativeCwd: ".",
		BaseOID: strings.Repeat("a", 40), ObjectFormat: "sha1",
	}
}
