package startupread

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type OwnerReader interface {
	IntentReader
	ReadAssumption(context.Context, string) (infrastartup.StartupAssumption, error)
	ReadPublication(context.Context, string) (infrastartup.OwnerPublication, error)
}

type passiveOwnerReader struct{ passiveIntentReader }

func (r passiveOwnerReader) ReadAssumption(ctx context.Context, name string) (infrastartup.StartupAssumption, error) {
	data, err := r.store.ReadInfrastructureRecordContext(ctx, name)
	if err != nil {
		return infrastartup.StartupAssumption{}, err
	}
	var record infrastartup.StartupAssumption
	if err = controlrecord.DecodeStrict(data, &record); err != nil {
		return infrastartup.StartupAssumption{}, err
	}
	return record, nil
}

func (r passiveOwnerReader) ReadPublication(ctx context.Context, name string) (infrastartup.OwnerPublication, error) {
	data, err := r.store.ReadInfrastructureRecordContext(ctx, name)
	if err != nil {
		return infrastartup.OwnerPublication{}, err
	}
	var record infrastartup.OwnerPublication
	if err = controlrecord.DecodeStrict(data, &record); err != nil {
		return infrastartup.OwnerPublication{}, err
	}
	return record, nil
}

func ReferencedIntent(ctx context.Context, reader IntentReader, pin taskdir.RootPin, reference infrastartup.StartupReference) (infrastartup.StartupIntent, error) {
	if err := reference.Validate(); err != nil {
		return infrastartup.StartupIntent{}, err
	}
	intent, err := ReadPinnedIntent(ctx, reader, pin, reference.Sequence)
	if err != nil {
		return infrastartup.StartupIntent{}, err
	}
	if err = reference.ValidateIntent(intent); err != nil {
		return infrastartup.StartupIntent{}, err
	}
	return intent, nil
}

func Assumption(ctx context.Context, reader OwnerReader, pin taskdir.RootPin, reference infrastartup.StartupReference) (infrastartup.StartupAssumption, error) {
	intent, err := ReferencedIntent(ctx, reader, pin, reference)
	if err != nil {
		return infrastartup.StartupAssumption{}, err
	}
	record, err := reader.ReadAssumption(ctx, recordpath.AssumptionName(reference.Sequence))
	if err != nil {
		return infrastartup.StartupAssumption{}, err
	}
	if _, err = record.Digest(intent); err != nil {
		return infrastartup.StartupAssumption{}, err
	}
	return record, nil
}

func Publication(ctx context.Context, reader OwnerReader, pin taskdir.RootPin, reference infrastartup.StartupReference) (infrastartup.OwnerPublication, error) {
	intent, err := ReferencedIntent(ctx, reader, pin, reference)
	if err != nil {
		return infrastartup.OwnerPublication{}, err
	}
	assumption, err := Assumption(ctx, reader, pin, reference)
	if err != nil {
		return infrastartup.OwnerPublication{}, err
	}
	record, err := reader.ReadPublication(ctx, recordpath.PublicationName(reference.Sequence))
	if err != nil {
		return infrastartup.OwnerPublication{}, err
	}
	if _, err = record.Digest(intent, assumption); err != nil {
		return infrastartup.OwnerPublication{}, err
	}
	return record, nil
}

// Passive observes the borrowed store without proving its contents.
func Passive(store *taskdir.ReadOnlyStore) OwnerReader {
	return passiveOwnerReader{passiveIntentReader{store}}
}
