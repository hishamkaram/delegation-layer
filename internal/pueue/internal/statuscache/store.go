package statuscache

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

const privateTaskObservationRecordName = "task-observation.ndjson"

// discardPrivateTaskObservation removes a snapshot whose publication failed,
// so no later caller reuses one that was never acknowledged.
func Discard(stateRoot string) error {
	if err := os.Remove(Path(stateRoot)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: discard unpublished private task observation: %w", protocol.ErrConfiguration, err)
	}
	return nil
}

func Path(stateRoot string) string {
	return filepath.Join(stateRoot, privatepath.SupervisorDirectory, privateTaskObservationRecordName)
}

func ReadFlight(stateRoot string, binding supervisorref.SupervisorRef) (flightID Flight, resultErr error) {
	file, err := recordfile.Open(Path(stateRoot))
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	return EntryFlight(file, binding), nil
}

func Read(stateRoot string, binding supervisorref.SupervisorRef) (snapshot queuestatus.QueueSnapshot, flight Flight, resultErr error) {
	file, err := recordfile.Open(Path(stateRoot))
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return queuestatus.QueueSnapshot{}, flight, nil
	}
	if err != nil {
		return queuestatus.QueueSnapshot{}, flight, err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	valid, err := privateTaskObservationHasFinalNewline(file)
	if err != nil {
		return queuestatus.QueueSnapshot{}, flight, err
	}
	if !valid {
		return queuestatus.QueueSnapshot{}, flight, nil
	}
	snapshot, flight = Decode(file, binding)
	return snapshot, flight, nil
}

func privateTaskObservationHasFinalNewline(file *os.File) (bool, error) {
	info, err := file.Stat()
	if err != nil {
		return false, err
	}
	if info.Size() == 0 {
		return false, nil
	}
	var last [1]byte
	if _, err = file.ReadAt(last[:], info.Size()-1); err != nil {
		return false, err
	}
	return last[0] == '\n', nil
}

func Publish(stateRoot string, data []byte) error {
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	return recordfile.Replace(base, Path(stateRoot), ".task-observation-", "private task observation", data, false)
}
