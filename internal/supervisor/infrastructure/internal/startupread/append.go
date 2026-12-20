package startupread

import (
	"context"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Sequence and epoch facts are derived from immutable records while the same
// canonical transaction serializes writers. Existing equal records remain
// retries; neither historical replay nor gap filling elects a fresh attempt.
func ValidateAppend(ctx context.Context, reader IntentReader, pin taskdir.RootPin, intent infrastartup.StartupIntent) error {
	latest, found, err := LatestPinnedIntent(ctx, reader, pin)
	if err != nil {
		return err
	}
	names, err := reader.Names(ctx)
	if err != nil {
		return err
	}
	existing := false
	for _, name := range names {
		if !strings.HasPrefix(name, "intent-") {
			continue
		}
		sequence, parseErr := recordpath.IntentSequence(name)
		if parseErr != nil {
			return reader.Refuse(parseErr)
		}
		saved, readErr := ReadPinnedIntent(ctx, reader, pin, sequence)
		if readErr != nil {
			return recordpath.EvidenceFault(readErr)
		}
		if sequence == intent.Sequence {
			existing = true
			continue
		}
		if saved.Epoch == intent.Epoch {
			return fmt.Errorf("%w: startup epoch already belongs to another sequence", infraorigin.ErrIdentity)
		}
	}
	if existing {
		return nil
	}
	var last uint64
	if found {
		last = latest.Sequence
	}
	if last == ^uint64(0) {
		return fmt.Errorf("%w: startup sequence exhausted", infraorigin.ErrIdentity)
	}
	if intent.Sequence != last+1 {
		return fmt.Errorf("%w: new startup intent must append the next sequence", infraorigin.ErrIdentity)
	}
	return nil
}
