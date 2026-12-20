package dispatchview_test

import (
	"errors"
	"io"
	"os"
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/app/dispatchview"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/publicjson"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	taskdispatchresult "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/teams"
)

func TestTeamDispatchSeparatesInvalidSelectionAndOperationalFailure(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		code    int
		failure string
	}{
		{"deleted member", teams.ErrNotFound, 2, "team_selection_invalid"},
		{"wrong project", teams.ErrProjectMismatch, 2, "team_selection_invalid"},
		{"catalog IO", teams.ErrUnavailable, 1, "team_catalog_unavailable"},
		{"catalog schema", teams.ErrSchema, 1, "team_catalog_unavailable"},
		{"joined validation and IO", errors.Join(taskteam.ErrInvalidTeamSelection, &os.PathError{Op: "open", Path: "redacted", Err: io.ErrUnexpectedEOF}), 1, "team_catalog_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := commandcapture.Of(dispatchview.Result(taskdispatchresult.DispatchResult{Record: taskdispatchresult.RecordAbsent, Phase: taskdispatchresult.DispatchValidate, Failure: admissionfailure.WithStage("resolve-team-member", tc.err)}))
			response := publicjson.RoundTrip(t, "dispatch", result.Response, result.Err)
			if result.Code != tc.code || response.Failure == nil || response.Failure.Code != tc.failure || response.Failure.ReasonCode == "" {
				t.Fatalf("wrong failure: %+v", result)
			}
			if result.Response.Team != nil {
				t.Fatal("failed selection advertised admitted Team")
			}
		})
	}
}
