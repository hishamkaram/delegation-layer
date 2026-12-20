package generation

import (
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// ErrExternalInspectionHandoffRequired retains the external-group recovery cause.
var ErrExternalInspectionHandoffRequired = prooferr.NewVerdict("external inspection journal requires private routing handoff")
