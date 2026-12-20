package collectionwait

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestCollectionPendingClassificationRejectsJoinedInfrastructureFault(t *testing.T) {
	if !PendingOnly(errors.Join(task.ErrNoSeal, task.ErrLockBusy)) {
		t.Fatal("pending sentinels were not recognized")
	}
	if PendingOnly(errors.Join(task.ErrNoSeal, errors.New("predicate evaluation failed"))) {
		t.Fatal("infrastructure fault was downgraded to pending")
	}
}

func TestCollectionWaitHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if Next(ctx, time.Now().Add(time.Minute)) {
		t.Fatal("canceled collection wait granted another attempt")
	}
}
