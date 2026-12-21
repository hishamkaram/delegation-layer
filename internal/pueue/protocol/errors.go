package protocol

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

const MaxControlBytes = 1 << 20

var (
	ErrInFlight              = errors.New("pueue command remains in flight")
	ErrPrivateRestorePartial = errors.New("private supervisor restore has a partial file")
	ErrPrivateRestoreLayout  = errors.New("private supervisor restore layout is unavailable or changed")
	ErrPrivateRestoreCorrupt = errors.New("private supervisor restore bytes are invalid")

	ErrConfiguration = errors.New("invalid pueue configuration")
	ErrBinding       = prooferr.NewVerdict("pueue binding changed or unsupported")
	// ErrPrivateSupervisorMigrationRequired means private supervisor launch
	// provenance could not be migrated safely by the current admission path.
	ErrPrivateSupervisorMigrationRequired = prooferr.NewVerdict("private supervisor migration is required")
	ErrUnknown                            = errors.New("pueue observation is unknown")
	ErrControlLimit                       = errors.New("pueue control output limit exceeded")
)
