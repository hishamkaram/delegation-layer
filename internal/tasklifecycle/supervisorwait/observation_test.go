package supervisorwait

import (
	"errors"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func TestStatusUncertaintyDoesNotHideStorageFault(t *testing.T) {
	if !UncertainOnly(errors.Join(queueprotocol.ErrUnknown, queueprotocol.ErrInFlight)) {
		t.Fatal("pure supervisor uncertainty was not recognized")
	}
	if UncertainOnly(errors.Join(queueprotocol.ErrUnknown, errors.New("predicate evaluation failed"))) {
		t.Fatal("storage fault was downgraded to supervisor uncertainty")
	}
}
