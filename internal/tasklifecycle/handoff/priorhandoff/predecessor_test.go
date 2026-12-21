package priorhandoff

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuationfailure"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/storefixture"
)

func TestContinuationFailureKeepsTerminalHandoffAuthority(t *testing.T) {
	store := storefixture.NewStore(t)
	prior := &taskspec.PriorSession{Provider: "fixture:test", ConversationID: "recorded-session", PredecessorTaskID: strings.Repeat("d", 32)}
	td, request := testsupport.NewAppTaskInStore(t, store, strings.Repeat("c", 32), true, prior)
	if err := td.ClaimSession(request.Provider, prior.ConversationID); err != nil {
		t.Fatal(err)
	}
	inspection, err := td.InspectContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	err = ReleaseTerminal(t.Context(), td, request, inspection)
	if continuationfailure.ReasonOf(err) != "predecessor_outcome_unavailable" || !errors.Is(err, errPredecessorOutcomeUnavailable) {
		t.Fatalf("unaccepted result allowed handoff: %v (%q)", err, continuationfailure.ReasonOf(err))
	}
	if _, cleanup, collectErr := td.Collect(predicateref.FixturePredicateRef()); collectErr != nil || cleanup != nil {
		t.Fatalf("accepting fixture result: %v", errors.Join(collectErr, cleanup))
	}
	inspection, err = td.InspectContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err = ReleaseTerminal(ctx, td, request, inspection)
	if continuationfailure.ReasonOf(err) != "predecessor_session_handoff_failed" || !errors.Is(err, context.Canceled) {
		t.Fatalf("handoff lost original cancellation: %v (%q)", err, continuationfailure.ReasonOf(err))
	}
	release := filepath.Join(store.Root, "sessions", taskdigest.ComputeSHA256([]byte(request.Provider+":"+prior.ConversationID)), request.TaskID+".release.json")
	if _, err = os.Stat(release); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused handoff published release: %v", err)
	}
	if err = ReleaseTerminal(t.Context(), td, request, inspection); err != nil {
		t.Fatalf("diagnostic altered a subsequent authorized handoff: %v", err)
	}
	if _, err = os.Stat(release); err != nil {
		t.Fatalf("authorized handoff did not publish release: %v", err)
	}
}
