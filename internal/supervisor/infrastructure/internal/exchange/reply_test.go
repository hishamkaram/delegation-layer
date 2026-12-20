package exchange_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contactio"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchange"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchangefixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/wirefixture"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

func TestOwnerContactVerifiedCompletionSurvivesLateContext(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancel", true: "deadline"}[deadline], func(t *testing.T) { checkOwnerContactLateContext(t, deadline) })
	}
}

func checkOwnerContactLateContext(t *testing.T, deadline bool) {
	t.Helper()
	// The completion policy is tested after verification, without a native timing
	// race or a production I/O hook. Native exchange tests prove reply verification.
	verified := wirefixture.OwnerReplyFixture()
	ctx, cancel := context.WithCancel(t.Context())
	if deadline {
		cancel()
		ctx, cancel = context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	}
	defer cancel()
	if !deadline {
		cancel()
	}
	lateErr := contactio.ContextError(ctx)
	if lateErr == nil {
		t.Fatal("late context observation missing")
	}
	reply, err := exchange.Complete(true, verified, nil, lateErr, nil)
	if err != nil || reply != verified {
		t.Fatalf("late context erased verified reply: %v", err)
	}
}

func TestOwnerContactVerifiedReplySurvivesCleanupFaults(t *testing.T) {
	verified := wirefixture.OwnerReplyFixture()
	wakeFault := errors.New("untrusted wake failure")
	closeFault := errors.New("untrusted close failure")
	reply, err := exchange.Complete(true, verified, nil, context.Canceled, errors.Join(wakeFault, closeFault))
	if reply != verified || !errors.Is(err, wakeFault) || !errors.Is(err, closeFault) || errors.Is(err, context.Canceled) || errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("verified cleanup result lost: %v", err)
	}
	exchangefixture.RequireContactError(t, err)
	if strings.Contains(err.Error(), "untrusted") {
		t.Fatal("cleanup diagnostic was not redacted")
	}
}

func TestOwnerContactFailedExchangeKeepsUnknownOutcomeAndCauses(t *testing.T) {
	cleanupFault := errors.New("untrusted cleanup failure")
	for _, exchangeErr := range []error{io.ErrShortWrite, io.EOF} {
		reply, err := exchange.Complete(false, wirefixture.OwnerReplyFixture(), exchangeErr, context.DeadlineExceeded, cleanupFault)
		if reply != (ownerframe.OwnerReply{}) || !errors.Is(err, exchangeErr) || !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, cleanupFault) || errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("failed exchange causes lost: %v", err)
		}
		exchangefixture.RequireContactError(t, err)
	}
}
