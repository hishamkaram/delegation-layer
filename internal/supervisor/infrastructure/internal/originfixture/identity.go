package originfixture

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/fixturepath"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

const OriginTestRootID = "0123456789abcdef0123456789abcdef"

func TestOrigin(t *testing.T) infraorigin.Origin {
	t.Helper()
	root := fixturepath.TempDir(t)
	origin, err := infraorigin.NewOrigin(root, OriginTestRootID)
	if err != nil {
		t.Fatal(err)
	}
	return origin
}
