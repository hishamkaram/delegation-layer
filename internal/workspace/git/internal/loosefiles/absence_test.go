package loosefiles

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitfixture"
)

func TestLooseRefsAbsentKeepsContextCause(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := Absent(ctx, gitfixture.Directory(t), []string{gitfixture.MissingRef})
	gitfixture.AssertErrorsIs(t, err, []error{ownedref.ErrRefUnreadable, context.Canceled})
}
