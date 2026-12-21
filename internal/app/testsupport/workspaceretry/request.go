package workspaceretry

import (
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspacebinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	workspacesettlement "github.com/hishamkaram/delegation-layer/internal/workspaces/release/settlement"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func Observer(adds, enqueues *atomic.Int32) func(queueprotocol.CommandEvent) {
	return func(event queueprotocol.CommandEvent) {
		if event.Stage != "entry" || slices.Contains(event.Argv, "--help") {
			return
		}
		if slices.Contains(event.Argv, "add") {
			adds.Add(1)
		}
		if slices.Contains(event.Argv, "enqueue") {
			enqueues.Add(1)
		}
	}
}

func Request(t *testing.T, fixture *recoveryfixture.RecoveryFixture, kind string) workspace.OperationRequest {
	t.Helper()
	deadline := time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)
	var subject usecontract.Subject
	var err error
	if kind == workspace.OperationRemove {
		release := releasecontract.ReleaseRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID, OperationID: strings.Repeat("a", 32), Discard: true}
		if err = fixture.Resource.RecordRelease(t.Context(), release); err != nil {
			t.Fatal(err)
		}
		subject, err = workspacesettlement.RemovalSubject(release)
	} else {
		intent := forgetcontract.ForgetIntent{SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID, OperationID: strings.Repeat("a", 32), BudgetNanos: int64(time.Minute), Deadline: deadline}
		if err = fixture.Resource.RecordForgetIntent(t.Context(), intent); err != nil {
			t.Fatal(err)
		}
		subject, err = workspacebinding.ForgetSubject(intent)
	}
	if err != nil {
		t.Fatal(err)
	}
	request := recoveryfixture.RecoveryOperationRequest(t, fixture, strings.Repeat("b", 32), kind, subject)
	request.Deadline = deadline
	request.Discard = kind == workspace.OperationRemove
	return request
}
