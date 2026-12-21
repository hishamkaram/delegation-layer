package resourcefixture

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

// The resource fixture has no mutable readings or native/provider probes. Each
// Dispatch still constructs and refreshes its own production resource gate.
type Available struct{}

func (Available) Check(context.Context, resourceadmission.TargetResolver) (resourceadmission.Assessment, error) {
	return resourceadmission.NewAssessment(time.Now(), resourceadmission.Scope{}, resourceadmission.Findings{}), nil
}

func (Available) Scope(context.Context, resourceadmission.TargetResolver) (resourceadmission.Scope, error) {
	return resourceadmission.Scope{}, nil
}
