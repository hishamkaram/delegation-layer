package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/dirscan"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/originadmission"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/origininventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/stagename"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/strayfile"
)

const originsDirectory = "gateway-origins"

func (s *Store) originDirectory(gateway string) string {
	return filepath.Join(s.Root, originsDirectory, originName(gateway))
}

func originName(gateway string) string { return taskdigest.ComputeSHA256([]byte(gateway)) }

func (s *Store) readOriginAdmissionContext(ctx context.Context, gateway string) (*originadmission.Record, error) {
	if err := taskorigin.ValidateConnectorID(gateway); err != nil {
		return nil, err
	}
	directory, err := s.openDir(s.originDirectory(gateway))
	if dirscan.Absent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names, err := originRecordNames(ctx, directory)
	if err != nil {
		return nil, err
	}
	var previous *originadmission.Record
	var digest string
	for _, name := range names {
		record, current, readErr := s.readOriginRecordContext(ctx, gateway, name)
		if readErr != nil {
			return nil, readErr
		}
		if err = record.ValidateSuccessor(previous, digest); err != nil {
			return nil, err
		}
		previous, digest = record, current
	}
	return previous, nil
}

// originRecordNames lists the admission records of one gateway in order and
// closes its directory. It leaves out unfinished writes and files of other
// programs. Any other name stays, so the record's reader refuses it.
func originRecordNames(ctx context.Context, directory *os.File) ([]string, error) {
	names, readErr := directory.Readdirnames(-1)
	names = strayfile.Drop(directory, names)
	if err := errors.Join(readErr, directory.Close(), ctx.Err()); err != nil {
		return nil, err
	}
	names = slices.DeleteFunc(names, stagename.Recognized)
	slices.Sort(names)
	return names, nil
}

func (s *Store) readOriginRecordContext(ctx context.Context, gateway, name string) (*originadmission.Record, string, error) {
	sequence, err := originadmission.Sequence(name)
	if err != nil {
		entry := entryrefusal.Entry{RootID: s.RootID, Folder: originsDirectory + "/" + originName(gateway), Kind: "gateway admission", Name: name}
		return nil, "", entry.Unexpected(err)
	}
	data, err := s.readBytesContext(ctx, filepath.Join(s.originDirectory(gateway), name), controlrecord.MaxControlRecordSize)
	if err != nil {
		return nil, "", err
	}
	return originadmission.Decode(data, s.RootID, gateway, sequence)
}

func (s *Store) requireOriginAdmissionContext(ctx context.Context, origin *taskorigin.GatewayOrigin) error {
	if origin == nil {
		return nil
	}
	state, err := s.readOriginAdmissionContext(ctx, origin.GatewayID)
	if err != nil {
		return err
	}
	if state == nil {
		return ErrOriginClosed
	}
	// Admission and refusal both rest on a visible state record, so that
	// record is proven durable first; a failed barrier is
	// prooferr.ErrUncertainDurability. An absent state refuses and proves nothing.
	if err = s.acknowledgeDirectory(s.originDirectory(origin.GatewayID)); err != nil {
		return err
	}
	if state.Admits(origin.AdmissionGeneration) {
		return nil
	}
	return ErrOriginClosed
}

// OriginBarrierContext excludes membership mutations without blocking live tasks.
// Contention is pending; callers retry the SAME explicit recovery transition.
func (s *Store) OriginBarrierContext(ctx context.Context, gateway, recovery, expected, generation, rootToken string) (result *originadmission.Record, resultErr error) {
	defer func() {
		if resultErr != nil {
			result = nil
		}
	}()
	if err := originadmission.ValidateInput(gateway, recovery, expected, generation); err != nil {
		return nil, err
	}
	ancestors, err := s.beginConnectorMutationContext(ctx, true)
	if err != nil {
		return nil, err
	}
	defer s.finishConnectorAncestors(&resultErr, ancestors)
	if err = s.requireOriginRootContext(ctx, rootToken); err != nil {
		return nil, err
	}
	old, err := s.readOriginAdmissionContext(ctx, gateway)
	if err != nil {
		return nil, err
	}
	next := originadmission.Record{SchemaVersion: task.SchemaVersion, RootID: s.RootID, GatewayID: gateway, RecoveryID: recovery, ExpectedGeneration: expected, Generation: generation}
	replay, err := originadmission.BarrierTransition(old, next)
	if err != nil {
		return nil, err
	}
	if replay {
		return s.verifyOriginAdmissionOwnedContext(ctx, old)
	}

	if old != nil {
		reused, scanErr := s.originGenerationUsedContext(ctx, gateway, generation, recovery)
		if scanErr != nil {
			return nil, scanErr
		}
		if reused {
			return nil, task.ErrRequestConflict
		}
	}
	return s.commitOriginAdmissionContext(ctx, old, next)
}

func (s *Store) requireOriginRootContext(ctx context.Context, expected string) error {
	if err := s.RequireConnectorEnabled(ctx); err != nil {
		return err
	}
	token, err := s.RootTokenContext(ctx)
	if err != nil {
		return err
	}
	if token != expected {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func (s *Store) originGenerationUsedContext(ctx context.Context, gateway, generation, recovery string) (bool, error) {
	directory, err := s.openDir(s.originDirectory(gateway))
	if err != nil {
		return false, err
	}
	names, err := originRecordNames(ctx, directory)
	if err != nil {
		return false, err
	}
	for _, name := range names {
		record, _, readErr := s.readOriginRecordContext(ctx, gateway, name)
		if readErr != nil {
			return false, readErr
		}
		if record.Generation == generation || record.RecoveryID == recovery {
			return true, nil
		}
	}
	return false, nil
}

func (s *Store) commitOriginAdmissionContext(ctx context.Context, old *originadmission.Record, next originadmission.Record) (*originadmission.Record, error) {
	next, err := originadmission.Successor(old, next)
	if err != nil {
		return nil, err
	}
	directory := s.originDirectory(next.GatewayID)
	if err = s.mkdirContext(ctx, directory, s.faultInjector); err != nil {
		return nil, err
	}
	data, err := recordcodec.MarshalControl(next)
	if err != nil {
		return nil, err
	}
	if err = s.commitConnectorRecordContext(ctx, directory, originadmission.Name(next.Sequence), data); err != nil {
		return nil, err
	}
	winner, err := s.readOriginAdmissionContext(ctx, next.GatewayID)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(winner, &next) {
		return nil, task.ErrInvariantFault
	}
	return winner, nil
}

// OriginReopenContext rechecks canonical membership under mutation EX before
// enabling this generation. A stale scan can never reopen admission.
func (s *Store) OriginReopenContext(ctx context.Context, gateway, recovery, generation, receipt, rootToken string) (result *originadmission.Record, resultErr error) {
	defer func() {
		if resultErr != nil {
			result = nil
		}
	}()
	ancestors, err := s.beginConnectorMutationContext(ctx, true)
	if err != nil {
		return nil, err
	}
	defer s.finishConnectorAncestors(&resultErr, ancestors)
	if err = s.requireOriginRootContext(ctx, rootToken); err != nil {
		return nil, err
	}
	state, err := s.readOriginAdmissionContext(ctx, gateway)
	if err != nil {
		return nil, err
	}
	if !state.MatchesRecovery(generation, recovery) {
		return nil, task.ErrRequestConflict
	}
	if state.AdmissionOpen {
		return s.verifyOpenedOriginRetryContext(ctx, state, receipt)
	}
	membership, err := s.scanOriginMembershipContext(ctx, gateway, nil)
	if err != nil {
		return nil, err
	}

	token, err := origininventory.CompletenessToken(*state, membership)
	if err != nil {
		return nil, err
	}
	if token != receipt {
		return nil, task.ErrRequestConflict
	}
	next := *state
	next.AdmissionOpen, next.MembershipSHA256 = true, membership
	return s.commitOriginAdmissionContext(ctx, state, next)
}

// InspectOriginAdmissionContext observes a registered origin under existing
// maintenance exclusion and verifies persistence. Absence never registers it.
func (r *ReadOnlyStore) InspectOriginAdmissionContext(ctx context.Context, gateway, rootToken string) (result *originadmission.Record, resultErr error) {
	resultErr = r.withBorrowedConnectorStoreContext(ctx, func(store *Store) (operationErr error) {
		if err := store.maintLock.LockSHNonblockingContext(ctx); err != nil {
			return err
		}
		defer store.finishConnectorMaintenance(&operationErr)
		if err := store.requireOriginRootContext(ctx, rootToken); err != nil {
			return err
		}
		state, err := store.readOriginAdmissionContext(ctx, gateway)
		if err != nil || state == nil {
			return err
		}
		result, err = store.verifyOriginAdmissionOwnedContext(ctx, state)
		return err
	})
	if resultErr != nil {
		return nil, resultErr
	}
	return result, nil
}

func (s *Store) verifyOriginAdmissionOwnedContext(ctx context.Context, expected *originadmission.Record) (*originadmission.Record, error) {
	directory := s.originDirectory(expected.GatewayID)
	path := filepath.Join(directory, originadmission.Name(expected.Sequence))
	file, err := s.openFile(path, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	err = errors.Join(s.connectorVerificationHook(path), ctx.Err())
	if err == nil {
		err = diskbarrier.BarrierFile(file)
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return nil, err
	}
	for _, parent := range []string{directory, filepath.Dir(directory), s.Root} {
		if err = errors.Join(s.connectorVerificationHook(parent), ctx.Err()); err != nil {
			return nil, err
		}
		if err = s.barrierDir(parent); err != nil {
			return nil, err
		}
	}
	winner, err := s.readOriginAdmissionContext(ctx, expected.GatewayID)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(winner, expected) {
		return nil, task.ErrInvariantFault
	}
	return winner, nil
}

func (s *Store) verifyOpenedOriginRetryContext(ctx context.Context, state *originadmission.Record, receipt string) (*originadmission.Record, error) {
	var prior originadmission.Record
	name := originadmission.Name(state.Sequence - 1)
	if err := s.readRecordContext(ctx, filepath.Join(s.originDirectory(state.GatewayID), name), &prior); err != nil {
		return nil, err
	}
	token, err := origininventory.CompletenessToken(prior, state.MembershipSHA256)
	if err != nil {
		return nil, err
	}
	if token != receipt {
		return nil, task.ErrRequestConflict
	}
	return s.verifyOriginAdmissionOwnedContext(ctx, state)
}
