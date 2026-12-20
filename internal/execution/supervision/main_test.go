package supervision_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/processfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
)

func TestMain(m *testing.M) { processfixture.Main(m) }

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }
