package priorhandoff

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	stopfacts "github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/storefixture"
)

// sessionDirectoryFault fails the barriers of one session directory while
// armed, after permitting the first: the release opens that existing
// directory through its creation path, then proves the claims it read.
type sessionDirectoryFault struct {
	faultfixture.BaseFaultInjector
	target   string
	armed    bool
	barriers int
	refused  int
}

func (f *sessionDirectoryFault) OnDirBarrier(path string) error {
	if !f.armed || path != f.target {
		return nil
	}
	f.barriers++
	if f.barriers == 1 {
		return nil
	}
	f.refused++
	return errors.New("injected session directory barrier failure")
}

// A predecessor stopped by its budget is handed off only once its session
// release succeeds: with the release's proof failing the handoff is refused
// beside the uncertainty, and a retry over the proven session hands it off.
func TestPredecessorHandoffIsRefusedWhenTheSessionReleaseIsUnproven(t *testing.T) {
	store := storefixture.NewStore(t)
	prior := &taskspec.PriorSession{Provider: "fixture:test", ConversationID: "recorded-session", PredecessorTaskID: strings.Repeat("d", 32)}
	td, request := testsupport.NewAppTaskInStore(t, store, strings.Repeat("c", 32), false, prior)
	if err := td.ClaimSession(request.Provider, prior.ConversationID); err != nil {
		t.Fatal(err)
	}
	budgetfixture.PrepareAppBudgetRecords(t, td)
	permit, err := td.PrepareStop("budget", "budget", time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStopReplyContext(t.Context(), "budget", stopfacts.StopReplyFacts{NumericTaskID: 7, Action: "kill", Acknowledged: true}); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStopObservationContext(t.Context(), "budget", stopfacts.StopObservationFacts{NumericTaskID: 7, State: "ended", Terminated: true}); err != nil {
		t.Fatal(err)
	}
	fault := &sessionDirectoryFault{target: filepath.Join(store.Root, "sessions", taskdigest.ComputeSHA256([]byte(request.Provider+":"+prior.ConversationID))), armed: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })

	handedOff, err := ReleaseInterrupted(t.Context(), td, request)
	if handedOff || !errors.Is(err, prooferr.ErrUncertainDurability) || fault.refused == 0 {
		t.Fatalf("handoff over an unproven session release = %t, %v after %d refused proofs; want no handoff and uncertain durability", handedOff, err, fault.refused)
	}
	fault.armed = false
	if handedOff, err = ReleaseInterrupted(t.Context(), td, request); !handedOff || err != nil {
		t.Fatalf("handoff over a proven session release = %t, %v; want the handoff", handedOff, err)
	}
}
