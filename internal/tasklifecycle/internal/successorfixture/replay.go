package successorfixture

import (
	"bytes"
	"strings"
	"testing"

	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

func Request(fixture teamfixture.Fixture) dispatchrequest.DispatchRequest {
	return dispatchrequest.DispatchRequest{
		Root: fixture.Store.Root, TaskID: strings.Repeat("c", 32), ResumeTask: fixture.Request.TaskID,
		Provider: fixture.Request.Provider, Cwd: fixture.Request.CanonicalCwd, BriefBytes: bytes.Clone(fixture.Brief),
		Config: taskrequest.TaskConfig{Permission: "read-only", Budget: "1m", Model: "successor-model-a", Effort: "successor-effort-a"},
	}
}

func Record(t *testing.T, fixture teamfixture.Fixture, request dispatchrequest.DispatchRequest) taskspec.TaskRecord {
	t.Helper()
	record, err := admissionrequest.BuildRequest(fixture.Store.RootID, request.TaskID, request.Provider, request.Cwd, request.Config, fixture.Brief, nil)
	if err != nil {
		t.Fatal(err)
	}
	record.Team = fixture.Request.Team.Clone()
	record.PriorSession = &taskspec.PriorSession{Provider: fixture.Request.Provider, ConversationID: "recorded-conversation", PredecessorTaskID: fixture.Request.TaskID}
	return record
}

func Persist(t *testing.T, fixture teamfixture.Fixture, record taskspec.TaskRecord) *taskdir.TaskDir {
	t.Helper()
	meta := *fixture.Meta
	meta.TaskID, meta.RequestedConfig = record.TaskID, record.RequestedConfig
	td, err := fixture.Store.CreateTask(record.TaskID, &record, fixture.Brief, &meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = td.ClaimSession(record.Provider, record.PriorSession.ConversationID); err != nil {
		t.Fatal(err)
	}
	teamfixture.Seal(t, teamfixture.Fixture{Store: fixture.Store, TaskDir: td, Request: &record, Meta: &meta, Brief: fixture.Brief})
	return td
}

func RequireResult(t *testing.T, result dispatchresult.DispatchResult, matching bool) {
	t.Helper()
	if matching {
		if err := result.Err(); err != nil {
			t.Fatalf("matching successor replay was rejected: %v; existing=%+v", err, result.Existing)
		}
		if result.Existing == nil || result.Creation != nil {
			t.Fatalf("matching replay did not use the existing-record owner: %+v", result)
		}
		return
	}
	causeassert.Require(t, "changed successor choices with inherited Team.Intent", result.Err(), task.ErrRequestConflict)
}
