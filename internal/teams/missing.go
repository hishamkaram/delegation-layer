package teams

import (
	"fmt"

	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
)

// notFoundError names the Team, or the member of an existing Team, that the
// catalog does not hold. It matches ErrNotFound.
type notFoundError struct{ team, scope, member string }

func (e *notFoundError) Error() string {
	if e.member != "" {
		return fmt.Sprintf("Team %q in the %s scope has no member %q. Run delegate teams show for that Team to see its members.", e.team, e.scope, e.member)
	}
	return fmt.Sprintf("there is no Team %q in the %s scope. Run delegate teams list to see the saved Teams.", e.team, e.scope)
}

func (e *notFoundError) Unwrap() error { return ErrNotFound }

func missingTeam(ref taskteam.TeamReference) error {
	return &notFoundError{team: ref.TeamID, scope: ref.Scope}
}

func missingMember(target taskteam.TeamTarget) error {
	return &notFoundError{team: target.Team.TeamID, scope: target.Team.Scope, member: target.MemberID}
}
