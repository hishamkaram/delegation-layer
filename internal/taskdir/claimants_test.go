package taskdir

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/sessionclaim"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

const (
	claimantProvider     = "fixture:test"
	claimantConversation = "shared-conversation"
	claimantEarly        = "11111111111111111111111111111111"
	claimantLate         = "22222222222222222222222222222222"
	claimantDamaged      = "33333333333333333333333333333333"
)

// writeClaim stores one claim record as an earlier process left it.
func writeClaim(t *testing.T, td *TaskDir, id, claimedAt string) {
	t.Helper()
	dir := td.sessionDirectory(claimantProvider, claimantConversation)
	testassert.Must(t, os.MkdirAll(dir, 0o700))
	data, err := json.Marshal(&sessionclaim.SessionClaimRecord{
		SchemaVersion: task.SchemaVersion, RootID: td.store.RootID, TaskID: id,
		Provider: claimantProvider, ConversationID: claimantConversation, ClaimedAt: claimedAt,
	})
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(filepath.Join(dir, id+".claim.json"), data, 0o600))
}

func claimantIDs(t *testing.T, td *TaskDir) []string {
	t.Helper()
	claimants, err := td.SessionClaimantsContext(t.Context(), claimantProvider, claimantConversation)
	testassert.Must(t, err)
	ids := make([]string, 0, len(claimants))
	for _, claimant := range claimants {
		ids = append(ids, claimant.TaskID)
	}
	return ids
}

func TestSessionClaimantsNameEveryClaimOldestFirst(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	// The later task has the shorter fraction, which plain text order gets wrong.
	writeClaim(t, td, claimantLate, "2026-01-01T00:00:00.5Z")
	writeClaim(t, td, claimantEarly, "2026-01-01T00:00:00.45Z")
	writeClaim(t, td, claimantDamaged, "2025-01-01T00:00:00Z")
	dir := td.sessionDirectory(claimantProvider, claimantConversation)
	testassert.Must(t, os.WriteFile(filepath.Join(dir, claimantDamaged+".claim.json"), []byte("{"), 0o600))
	for _, name := range []string{claimantEarly + ".release.json", "not-a-task.claim.json", ".session.lock"} {
		testassert.Must(t, os.WriteFile(filepath.Join(dir, name), nil, 0o600))
	}
	if got, want := claimantIDs(t, td), []string{claimantEarly, claimantLate, claimantDamaged}; !slices.Equal(got, want) {
		t.Fatalf("claimants = %v, want %v", got, want)
	}
}

func TestSessionClaimantsReadTheClaimThatAContinuationWrites(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	testassert.Must(t, td.ClaimSession(claimantProvider, claimantConversation))
	claimants, err := td.SessionClaimantsContext(t.Context(), claimantProvider, claimantConversation)
	testassert.Must(t, err)
	if len(claimants) != 1 || claimants[0].TaskID != td.TaskID || claimants[0].ClaimedAt.IsZero() {
		t.Fatalf("claimants = %+v", claimants)
	}
}

func TestSessionClaimantsOfAnUnclaimedConversationCreateNothing(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	if got := claimantIDs(t, td); len(got) != 0 {
		t.Fatalf("claimants = %v", got)
	}
	testfiles.RequireAbsent(t, td.sessionDirectory(claimantProvider, claimantConversation))
}

func TestSessionClaimantsReportAFolderThatCannotBeListed(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	dir := td.sessionDirectory(claimantProvider, claimantConversation)
	testassert.Must(t, os.MkdirAll(filepath.Dir(dir), 0o700))
	testassert.Must(t, os.WriteFile(dir, nil, 0o600))
	if claimants, err := td.SessionClaimantsContext(t.Context(), claimantProvider, claimantConversation); err == nil {
		t.Fatalf("a folder that is a file listed %+v", claimants)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := td.SessionClaimantsContext(cancelled, claimantProvider, claimantConversation); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled listing = %v", err)
	}
}
