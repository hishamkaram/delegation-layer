package teamfailure

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"

	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/teams"
	"github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

func TestTeamsErrorExitCodeKeepsOperationalFaults(t *testing.T) {
	for _, err := range []error{contract.ErrInvalidDefinition, taskteam.ErrInvalidTeamSelection, teams.ErrNotFound, teams.ErrConflict, teams.ErrCatalogIdentity, teams.ErrProjectContext, teams.ErrProjectMismatch} {
		if exit := ExitCode(err); exit != 2 {
			t.Fatalf("input error exit=%d: %v", exit, err)
		}
	}
	for _, err := range []error{
		teams.ErrUnavailable, teams.ErrSchema, context.Canceled,
		errors.Join(teams.ErrConflict, teams.ErrUnavailable),
		errors.Join(teams.ErrNotFound, &os.PathError{Op: "close", Path: "catalog", Err: os.ErrPermission}),
		errors.Join(contract.ErrInvalidDefinition, io.ErrClosedPipe),
		fmt.Errorf("lookup: %w", errors.Join(teams.ErrNotFound, io.ErrUnexpectedEOF)),
		errors.Join(teams.ErrConflict, errors.New("unclassified close fault")),
	} {
		if exit := ExitCode(err); exit != 1 {
			t.Fatalf("operational error exit=%d: %v", exit, err)
		}
	}
	if exit := ExitCode(nil); exit != 0 {
		t.Fatalf("success exit=%d", exit)
	}
}
