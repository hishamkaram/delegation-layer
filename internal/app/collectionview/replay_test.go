package collectionview_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/timeoutproof"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func TestCollectReplaysCommittedWinnerBeforeMalformedTimeoutMetadata(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, true)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	if _, cleanupErr, collectErr := td.Collect(predicateref.FixturePredicateRef()); cleanupErr != nil || collectErr != nil {
		t.Fatalf("preparing terminal winner cleanup=%v collect=%v", cleanupErr, collectErr)
	}
	stopDir := filepath.Join(td.Dir, "stop")
	if err := os.MkdirAll(stopDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stopDir, "bad.request.json"), []byte("malformed"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr strings.Builder
	code := app.Run([]string{"collect", req.TaskID, "--root", store.Root, "--json"}, &stdout, &stderr, app.Dependencies{})
	var response controlresponse.Envelope
	if err := json.Unmarshal([]byte(stdout.String()), &response); err != nil {
		t.Fatal(err)
	}
	if response.Outcome == nil || response.Publication != task.PublicationCommitted.String() {
		t.Fatalf("committed winner was hidden by timeout metadata: code=%d response=%+v stderr=%q", code, response, stderr.String())
	}
}

func TestCollectDecoratesAlreadyPublishedOutcomeWithTimeoutContinuation(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, true)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	timeoutproof.Seed(t, td)
	if _, cleanupErr, collectErr := td.Collect(predicateref.FixturePredicateRef()); cleanupErr != nil || collectErr != nil {
		t.Fatalf("preparing terminal winner cleanup=%v collect=%v", cleanupErr, collectErr)
	}

	var stdout, stderr strings.Builder
	code := app.Run([]string{"collect", req.TaskID, "--root", store.Root, "--json"}, &stdout, &stderr, app.Dependencies{})
	var response controlresponse.Envelope
	if err := json.Unmarshal([]byte(stdout.String()), &response); err != nil {
		t.Fatal(err)
	}
	if code != 0 || response.Publication != task.PublicationCommitted.String() || response.Status != "timed_out" || response.Continuation == nil {
		t.Fatalf("published timeout metadata was omitted: code=%d response=%+v stderr=%q", code, response, stderr.String())
	}
}
