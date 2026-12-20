package plan

import (
	"fmt"
	"strings"

	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopeid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

// Plan is the immutable, durable locator chosen before a native scope is
// created. Registration later records the stronger identity of the created
// object. A plan authorizes inspection of exactly one prospective scope; it
// does not authorize signalling a process.
type Plan struct {
	kind       lifetimebackend.Kind
	assurance  lifetimebackend.Assurance
	identifier string
}

// NewPlan reconstructs a durable scope plan after validating its shape.
func NewPlan(kind lifetimebackend.Kind, assurance lifetimebackend.Assurance, identifier string) (Plan, error) {
	plan := Plan{kind: kind, assurance: assurance, identifier: identifier}
	if err := Validate(plan); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

func (p Plan) Kind() lifetimebackend.Kind           { return p.kind }
func (p Plan) Assurance() lifetimebackend.Assurance { return p.assurance }
func (p Plan) Identifier() string                   { return p.identifier }

func Validate(plan Plan) error {
	if plan.identifier == "" || strings.ContainsRune(plan.identifier, '\x00') {
		return fmt.Errorf("%w: empty or NUL scope plan", scopeerr.ErrInvalidRef)
	}
	switch plan.kind {
	case lifetimebackend.KindCgroupV2:
		if plan.assurance != lifetimebackend.AssuranceExact {
			return fmt.Errorf("%w: cgroup-v2 plan requires exact assurance", scopeerr.ErrInvalidRef)
		}
		return validatePlatformPlan(plan)
	case lifetimebackend.KindProcessGroup:
		if plan.assurance != lifetimebackend.AssuranceCooperative {
			return fmt.Errorf("%w: process-group plan requires cooperative assurance", scopeerr.ErrInvalidRef)
		}
		return scopeid.ValidateGroup(plan.identifier)
	default:
		return fmt.Errorf("%w: unknown scope plan kind %q", scopeerr.ErrInvalidRef, plan.kind)
	}
}

func ProcessGroup(rootID, ownerKind, taskID string) Plan {
	return Plan{
		kind:       lifetimebackend.KindProcessGroup,
		assurance:  lifetimebackend.AssuranceCooperative,
		identifier: scopeid.Group(rootID, ownerKind, taskID),
	}
}
