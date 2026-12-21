package completionread_test

import (
	"context"
	"errors"
	"testing"

	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
)

func TestCanceledCompletedReadHonorsCallerContext(t *testing.T) {
	_, op := opfixture.Open(t, opjournal.OpenOperation, "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := op.ReadCompletedContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled completed read returned %v", err)
	}
}
