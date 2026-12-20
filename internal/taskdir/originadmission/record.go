package originadmission

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
)

// Record is root-owned generation state, never a task execution ledger.
type Record struct {
	SchemaVersion      int    `json:"schema_version"`
	RootID             string `json:"root_id"`
	GatewayID          string `json:"gateway_id"`
	RecoveryID         string `json:"recovery_id"`
	ExpectedGeneration string `json:"expected_generation"`
	Generation         string `json:"generation"`
	AdmissionOpen      bool   `json:"admission_open"`
	Sequence           uint64 `json:"sequence"`
	PreviousSHA256     string `json:"previous_sha256,omitempty"`
	MembershipSHA256   string `json:"membership_sha256,omitempty"`
}

func (r Record) ValidateSuccessor(previous *Record, digest string) error {
	expected := uint64(1)
	if previous != nil {
		expected = previous.Sequence + 1
	}
	if r.Sequence != expected || r.PreviousSHA256 != digest {
		return taskfault.ErrIdentityMismatch
	}
	if !r.AdmissionOpen {
		return nil
	}
	if previous == nil || previous.AdmissionOpen || previous.Generation != r.Generation || previous.RecoveryID != r.RecoveryID {
		return task.ErrInvariantFault
	}
	return nil
}

func ValidateInput(gateway, recovery, expected, generation string) error {
	for _, id := range []string{gateway, recovery, generation} {
		if err := taskorigin.ValidateConnectorID(id); err != nil {
			return err
		}
	}
	if expected != "" {
		if err := taskorigin.ValidateConnectorID(expected); err != nil {
			return err
		}
	}
	if generation == expected {
		return task.ErrRequestConflict
	}
	return nil
}

func BarrierTransition(old *Record, next Record) (bool, error) {
	if old == nil {
		if next.ExpectedGeneration != "" {
			return false, task.ErrRequestConflict
		}
		return false, nil
	}
	if old.RecoveryID == next.RecoveryID {
		if old.Generation == next.Generation && old.ExpectedGeneration == next.ExpectedGeneration && !old.AdmissionOpen {
			return true, nil
		}
		return false, task.ErrRequestConflict
	}
	if old.Generation != next.ExpectedGeneration {
		return false, task.ErrRequestConflict
	}
	return false, nil
}

func Name(sequence uint64) string { return fmt.Sprintf("%020d.json", sequence) }

func Sequence(name string) (uint64, error) {
	sequence, err := strconv.ParseUint(strings.TrimSuffix(name, ".json"), 10, 64)
	if err != nil || name != Name(sequence) {
		return 0, task.ErrEvidenceFault
	}

	return sequence, nil
}

func Decode(data []byte, rootID, gateway string, sequence uint64) (*Record, string, error) {
	var record Record
	if err := controlrecord.DecodeStrict(data, &record); err != nil {
		return nil, "", err
	}
	if record.SchemaVersion != task.SchemaVersion || record.RootID != rootID || record.GatewayID != gateway || record.Sequence != sequence {
		return nil, "", taskfault.ErrIdentityMismatch
	}
	for _, id := range []string{record.RecoveryID, record.Generation} {
		if err := taskorigin.ValidateConnectorID(id); err != nil {
			return nil, "", err
		}
	}
	return &record, taskdigest.ComputeSHA256(data), nil
}

func Successor(old *Record, next Record) (Record, error) {
	next.Sequence = 1
	if old != nil {
		next.Sequence = old.Sequence + 1
		data, err := recordcodec.MarshalControl(old)
		if err != nil {
			return Record{}, err
		}
		next.PreviousSHA256 = taskdigest.ComputeSHA256(data)
	}
	return next, nil
}

func (r *Record) MatchesGeneration(generation string) bool {
	return r != nil && r.Generation == generation
}

func (r *Record) MatchesRecovery(generation, recovery string) bool {
	return r.MatchesGeneration(generation) && r.RecoveryID == recovery
}

func (r *Record) Admits(generation string) bool { return r.AdmissionOpen && r.Generation == generation }
