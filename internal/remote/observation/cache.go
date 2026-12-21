// Package observation maintains dated remote reports without granting task authority.
package observation

import (
	"context"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/observationindex"
)

type Record struct {
	Sequence   uint64            `json:"sequence,omitempty"`
	ObservedAt string            `json:"observed_at"`
	Response   protocol.Response `json:"response"`
}

// Save writes the derived observation cache after a report. It is a write,
// so it verifies the retained records before its Put and proves them; its
// failure is only a diagnostic and never fails the report it follows.
func Save(ctx context.Context, records *taskdir.ControlDir, response protocol.Response) error {
	if err := response.Validate(); err != nil {
		return err
	}
	return records.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		names, err := observationNames(tx)
		if err != nil {
			return err
		}
		if _, err = verifyRetainedObservations(tx, names); err != nil {
			return err
		}
		// The cache record derives from the intent the observation was
		// requested for, so a reference without a valid intent publishes
		// nothing. The transaction proves this read with the retained
		// records before its first prune or publication.
		if _, err = intentrecord.Read(tx); err != nil {
			return err
		}
		if err = pruneObservations(tx, names, observationindex.Retained); err != nil {
			return err
		}
		var sequence uint64
		if len(names) > 0 {
			sequence, _ = observationindex.Sequence(names[0])
		}
		if sequence == ^uint64(0) {
			return fmt.Errorf("%w: observation sequence exhausted", protocol.ErrProtocol)
		}
		sequence++
		name, err := observationindex.Name(sequence)
		if err != nil {
			return err
		}
		observation := Record{Sequence: sequence, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Response: response}
		if _, err = tx.Put(name, observation); err != nil {
			return err
		}
		// A crash here leaves at most three records. The next writer first retires
		// the extra old generation before publishing another cache record.
		return pruneObservations(tx, append([]string{name}, names[:min(len(names), observationindex.Retained)]...), observationindex.Retained)
	})
}

func observationNames(tx *taskdir.ControlTransaction) ([]string, error) {
	names, err := tx.RecordNames()
	if err != nil {
		return nil, err
	}
	observations := make([]string, 0, observationindex.Retained+1)
	for _, name := range names {
		if _, ok := observationindex.Sequence(name); ok {
			observations = append(observations, name)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(observations)))
	return observations, nil
}

func readObservation(tx *taskdir.ControlTransaction, name string) (Record, error) {
	var observation Record
	if err := tx.Read(name, &observation); err != nil {
		return observation, err
	}
	return observation, validateObservation(name, observation)
}

func validateObservation(name string, observation Record) error {
	sequence, ok := observationindex.Sequence(name)
	if !ok || sequence == 0 || observation.Sequence != sequence {
		return fmt.Errorf("%w: observation generation mismatch", protocol.ErrProtocol)
	}
	if _, err := time.Parse(time.RFC3339Nano, observation.ObservedAt); err != nil {
		return fmt.Errorf("%w: invalid observation timestamp", protocol.ErrProtocol)
	}
	if err := observation.Response.Validate(); err != nil {
		return err
	}
	return nil
}

func verifyRetainedObservations(tx *taskdir.ControlTransaction, names []string) (latest Record, resultErr error) {
	for index, name := range names[:min(len(names), observationindex.Retained)] {
		observation, err := readObservation(tx, name)
		if err != nil {
			return latest, err
		}
		if err = tx.Verify(name, observation); err != nil {
			return latest, err
		}
		if index == 0 {
			latest = observation
		}
	}
	return latest, nil
}

func pruneObservations(tx *taskdir.ControlTransaction, names []string, keep int) error {
	for _, name := range names[min(len(names), keep):] {
		observation, err := readObservation(tx, name)
		if err != nil {
			return err
		}
		if err = tx.RemoveCacheRecord(observationindex.Family, observation.Sequence, observation); err != nil {
			return err
		}
	}
	return nil
}

// ReadLast validates the two retained origin observations without
// opening a writable reference, taking its control lock or pruning history.
func ReadLast(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, intent protocol.Intent) (Record, error) {
	if err := intent.Validate(); err != nil {
		return Record{}, err
	}
	if intent.TaskID != id || intent.OriginRootID != reader.RootID() {
		return Record{}, protocol.ErrIdentity
	}
	names, err := reader.RemoteIndexObservationNames(ctx, id)
	if err != nil {
		return Record{}, err
	}
	if len(names) == 0 {
		return Record{}, os.ErrNotExist
	}
	var latest Record
	for index, name := range names {
		var observation Record
		if err = reader.ReadCanonicalRemoteRecord(ctx, id, true, false, name, &observation); err != nil {
			return Record{}, err
		}
		if err = validateObservation(name, observation); err != nil {
			return Record{}, err
		}
		if observation.Response.Identity.RootID != "" {
			if err = intent.Destination.Match(observation.Response.Identity); err != nil {
				return Record{}, err
			}
		}
		if index == 0 {
			latest = observation
		}
	}
	return latest, nil
}

func Latest(tx *taskdir.ControlTransaction) (Record, error) {
	names, err := observationNames(tx)
	if err != nil {
		return Record{}, err
	}
	if len(names) == 0 {
		return Record{}, os.ErrNotExist
	}
	return verifyRetainedObservations(tx, names)
}
