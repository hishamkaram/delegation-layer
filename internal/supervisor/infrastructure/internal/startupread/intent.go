package startupread

import (
	"context"
	"os"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/rootidentity"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// LatestIntent is passive. Missing journal storage is absence; a listed
// record that disappears while being read is instead an evidence fault.
func LatestIntent(ctx context.Context, store *taskdir.ReadOnlyStore) (infrastartup.StartupIntent, bool, error) {
	if store == nil {
		return infrastartup.StartupIntent{}, false, os.ErrInvalid
	}
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return infrastartup.StartupIntent{}, false, err
	}
	intent, found, err := LatestPinnedIntent(ctx, passiveIntentReader{store}, pin)
	if err != nil {
		return infrastartup.StartupIntent{}, false, err
	}
	current, err := store.PinRootContext(ctx)
	if err == nil && !pin.Equal(current) {
		err = taskfault.ErrIdentityMismatch
	}
	if err != nil {
		return infrastartup.StartupIntent{}, false, err
	}
	return intent, found, nil
}

type IntentReader interface {
	Names(context.Context) ([]string, error)
	ReadIntent(context.Context, string) (infrastartup.StartupIntent, error)
	// Refuse returns a verdict decided from the names listed or records read
	// so far. A transaction reader returns it only once they are proven; a
	// passive reader proves nothing and returns it as a report.
	Refuse(verdict error) error
}

type passiveIntentReader struct{ store *taskdir.ReadOnlyStore }

func (r passiveIntentReader) Names(ctx context.Context) ([]string, error) {
	return r.store.InfrastructureRecordNamesContext(ctx)
}

func (passiveIntentReader) Refuse(verdict error) error { return verdict }

func (r passiveIntentReader) ReadIntent(ctx context.Context, name string) (infrastartup.StartupIntent, error) {
	data, err := r.store.ReadInfrastructureRecordContext(ctx, name)
	if err != nil {
		return infrastartup.StartupIntent{}, err
	}
	var intent infrastartup.StartupIntent
	if err = controlrecord.DecodeStrict(data, &intent); err != nil {
		return infrastartup.StartupIntent{}, err
	}
	return intent, nil
}

func ReadPinnedIntent(ctx context.Context, reader IntentReader, pin taskdir.RootPin, sequence uint64) (infrastartup.StartupIntent, error) {
	if sequence == 0 {
		return infrastartup.StartupIntent{}, infraorigin.ErrIdentity
	}
	intent, err := reader.ReadIntent(ctx, recordpath.IntentName(sequence))
	if err != nil {
		return infrastartup.StartupIntent{}, err
	}
	if err = rootidentity.ValidateHistoricalIntent(intent, pin); err != nil {
		return infrastartup.StartupIntent{}, err
	}
	if intent.Sequence != sequence {
		return infrastartup.StartupIntent{}, task.ErrEvidenceFault
	}
	return intent, nil
}

func LatestPinnedIntent(ctx context.Context, reader IntentReader, pin taskdir.RootPin) (infrastartup.StartupIntent, bool, error) {
	names, err := reader.Names(ctx)
	if task.RecordAbsent(err) {
		return infrastartup.StartupIntent{}, false, nil
	}
	if err != nil {
		return infrastartup.StartupIntent{}, false, err
	}
	var latest uint64
	for _, name := range names {
		if !strings.HasPrefix(name, "intent-") {
			continue
		}
		sequence, parseErr := recordpath.IntentSequence(name)
		if parseErr != nil {
			return infrastartup.StartupIntent{}, false, reader.Refuse(parseErr)
		}
		latest = max(latest, sequence)
	}
	if latest == 0 {
		return infrastartup.StartupIntent{}, false, nil
	}
	intent, err := ReadPinnedIntent(ctx, reader, pin, latest)
	if err != nil {
		return infrastartup.StartupIntent{}, false, recordpath.EvidenceFault(err)
	}
	return intent, true, nil
}
