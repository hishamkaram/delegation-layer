// Package recordfault defines shared record validation errors and their durability semantics.
package recordfault

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

var (
	ErrUnsupportedSchema = errors.New("unsupported schema version")
	ErrIdentityMismatch  = prooferr.NewVerdict("record identity does not match expected task or root")
	ErrInvalidEnum       = errors.New("invalid enum value")
)
