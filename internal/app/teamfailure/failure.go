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
