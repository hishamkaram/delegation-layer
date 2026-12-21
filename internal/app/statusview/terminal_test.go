package statusview_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestStatusTerminalWinnerSkipsSupervisorReconciliation(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, true)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	if _, cleanupErr, collectErr := td.Collect(predicateref.FixturePredicateRef()); cleanupErr != nil || collectErr != nil {
		t.Fatalf("preparing terminal winner cleanup=%v collect=%v", cleanupErr, collectErr)
	}

	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"status", req.TaskID, "--root", store.Root, "--json"}, &stdout, &stderr, app.Dependencies{SupervisorOptions: pueue.Options{Observer: func(queueprotocol.CommandEvent) { t.Fatal("terminal status invoked supervisor") }}})
	if code != 0 {
		t.Fatalf("terminal status exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Publication != task.PublicationCommitted.String() || response.Outcome == nil {
		t.Fatalf("terminal winner was not preserved: %+v", response)
	}
}
