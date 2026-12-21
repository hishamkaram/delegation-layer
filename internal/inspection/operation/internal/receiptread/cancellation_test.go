package receiptread_test

import (
	"context"
	"errors"
	"os"
	"testing"

	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
)

func TestCanceledReceiptContextCannotPublishAuthority(t *testing.T) {
	_, op := opfixture.Open(t, opjournal.OpenOperation, "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := op.RecordReceiptContext(ctx, 42); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled receipt context returned %v", err)
	}
	if _, err := op.Receipt(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled receipt context published authority: %v", err)
	}
}
