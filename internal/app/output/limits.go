package output

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
)

const (
	// SchemaVersion is the stable public control-response schema.
	SchemaVersion = 1
	// MaxJSONResponseBytes is the ordinary public JSON response bound; schedule
	// show and guarded controls select their own presentation bounds. Only
	// diagnostic text may be shortened to fit.
	MaxJSONResponseBytes = controlrecord.MaxControlRecordSize
)

// ErrJSONResponseTooLarge reports that authority and descriptor fields alone
// cannot fit in the complete JSON response bound.
var ErrJSONResponseTooLarge = fmt.Errorf("%w: JSON response exceeds maximum permitted size", controlrecord.ErrControlRecordTooBig)
