package teamfailure

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/teams"
	"github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

type Failure struct {
	Code       string `json:"code"`
	NextAction string `json:"next_action"`
}

// teamsInputError marks failures from an already completed pure validation.
// Its cause cannot contain I/O; transport and catalog failures stay outside it.
type teamsInputError struct{ cause error }

func InvalidInput(cause error) error { return &teamsInputError{cause: cause} }

func (err *teamsInputError) Error() string   { return err.cause.Error() }
func (err *teamsInputError) Unwrap() error   { return err.cause }
func (err *teamsInputError) teamsPureInput() {}

// ExitCode accepts only errors whose entire tree is known input
// failure. Any joined I/O or unrecognized fault retains operational exit 1.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	// Match this node's private marker only; searching descendants with As
	// would let a pure child hide an unrelated joined I/O sibling.
	if _, pure := err.(interface{ teamsPureInput() }); pure {
		return 2
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		children := joined.Unwrap()
		if len(children) == 0 {
			return 1
		}
		for _, child := range children {
			if ExitCode(child) != 2 {
				return 1
			}
		}
		return 2
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		cause := wrapped.Unwrap()
		if cause == nil {
			return 1
		}
		return ExitCode(cause)
	}
	for _, inputError := range []error{contract.ErrInvalidDefinition, taskteam.ErrInvalidTeamSelection, controlrecord.ErrControlRecordTooBig, teams.ErrNotFound, teams.ErrConflict, teams.ErrCatalogIdentity, teams.ErrProjectContext, teams.ErrProjectMismatch} {
		if errors.Is(err, inputError) {
			return 2
		}
	}
	return 1
}

func Describe(err error) *Failure {
	failure := &Failure{Code: "catalog_io", NextAction: "inspect_before_retry"}
	if ExitCode(err) == 1 {
		if errors.Is(err, teams.ErrSchema) {
			failure.Code = "catalog_schema"
		}
		return failure
	}
	failure.Code, failure.NextAction = "invalid_input", "correct_request"
	for _, item := range []struct {
		err  error
		code string
	}{{teams.ErrNotFound, "not_found"}, {teams.ErrConflict, "revision_conflict"}, {teams.ErrCatalogIdentity, "catalog_identity"}, {teams.ErrProjectMismatch, "project_mismatch"}, {teams.ErrProjectContext, "project_context"}, {contract.ErrInvalidDefinition, "invalid_definition"}} {
		if errors.Is(err, item.err) {
			failure.Code = item.code
			break
		}
	}
	if failure.Code == "revision_conflict" {
		failure.NextAction = "inspect_current_revision"
	}
	return failure
}

// Explain states why a Team read failed, and one next step. The text has no
// path and no Team name, so an answer that hides its cause can carry it.
func Explain(err error) string {
	switch Describe(err).Code {
	case "not_found":
		return "This Team catalog has no such Team, Member or default in the selected scope. Run delegate teams list --json with the same project to see the saved ones."
	case "project_context", "project_mismatch":
		return "The project folder given with this Team read is not usable, or it is not the Team's project. Check the cwd and the project root."
	case "catalog_identity":
		return "The Team catalog is not the one that this read expects. Read the Teams again, then select the Team from the new answer."
	case "catalog_schema":
		return "This Delegate does not accept the Team catalog file as a catalog that it can use. Keep the file, and run delegate teams list --json for the details."
	case "invalid_definition":
		return "This Delegate does not accept a Team that the catalog holds: its saved definition is not valid here. Keep the catalog, and run delegate teams list --json with the same project for the details."
	case "invalid_input", "revision_conflict":
		return "The Team read is not valid for the current catalog. Correct it using delegate teams --help, then run it again."
	default:
		return "This Team read did not complete. Run delegate teams list --json with the same project for the details."
	}
}
