package occurrencerow

import (
	"database/sql"
	"errors"
	"fmt"
	"math"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	scheduleinstant "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/instant"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/internal/sqlitestore/internal/storedvalue"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// Stored rows are decoded field by field and validated with the contract.
// Nullable columns form all-or-nothing tuples; a partial tuple, an empty
// optional text, or an out-of-range enum is an invariant fault, never a
// silently coerced zero value.

const Columns = `task_id, schedule_id, due_unix_nanos, armed_at_unix_nanos,
	observed_at_unix_nanos, admission, liveness, publication, outcome_sha256, fault_code,
	released_at_unix_nanos, release_kind, release_ref,
 (SELECT attempt_json FROM occurrence_attempts WHERE occurrence_attempts.task_id = occurrences.task_id)`

type Row struct {
	taskID, scheduleID                             string
	due, armedAt                                   int64
	observedAt, admission, liveness, publication   sql.NullInt64
	outcomeSHA256, faultCode, releaseKind, release sql.NullString
	releasedAt                                     sql.NullInt64
	attempt                                        []byte
}

// Scan reads Columns in order using database/sql scan semantics.
func (r *Row) Scan(source interface{ Scan(...any) error }) error {
	return source.Scan(
		&r.taskID, &r.scheduleID, &r.due, &r.armedAt,
		&r.observedAt, &r.admission, &r.liveness, &r.publication, &r.outcomeSHA256, &r.faultCode,
		&r.releasedAt, &r.releaseKind, &r.release, &r.attempt,
	)
}

func (r *Row) Decode() (scheduleoccurrence.Occurrence, error) {
	occurrence := scheduleoccurrence.Occurrence{
		TaskID:     r.taskID,
		ScheduleID: r.scheduleID,
		Due:        scheduleinstant.InstantFromUnixNanos(r.due),
		ArmedAt:    scheduleinstant.InstantFromUnixNanos(r.armedAt),
	}
	if len(r.attempt) > 0 {
		if err := controlrecord.DecodeStrict(r.attempt, &occurrence.Attempt); err != nil {
			return scheduleoccurrence.Occurrence{}, storedvalue.Fault("attempt", err)
		}
		if occurrence.Attempt == nil {
			return scheduleoccurrence.Occurrence{}, storedvalue.Fault("attempt", fmt.Errorf("null attempt"))
		}
	}
	observation, err := r.observation()
	if err == nil {
		occurrence.Observation = observation
		occurrence.Release, err = r.releaseFact()
	}
	if err == nil {
		err = scheduleoccurrence.ValidateOccurrence(occurrence)
	}
	if err != nil {
		return scheduleoccurrence.Occurrence{}, storedvalue.Fault("occurrence "+r.taskID, err)
	}
	return occurrence, nil
}

func (r *Row) observation() (*scheduleoccurrence.Observation, error) {
	present := []bool{r.observedAt.Valid, r.admission.Valid, r.liveness.Valid, r.publication.Valid}
	if !allEqual(present) {
		return nil, errors.New("partial observation tuple")
	}
	if !r.observedAt.Valid {
		if r.outcomeSHA256.Valid || r.faultCode.Valid {
			return nil, errors.New("observation facts without an observation")
		}
		return nil, nil
	}
	admission, admissionErr := smallEnum("admission", r.admission.Int64)
	liveness, livenessErr := smallEnum("liveness", r.liveness.Int64)
	publication, publicationErr := smallEnum("publication", r.publication.Int64)
	outcome, outcomeErr := optionalText("outcome digest", r.outcomeSHA256)
	fault, faultErr := optionalText("fault code", r.faultCode)
	if err := errors.Join(admissionErr, livenessErr, publicationErr, outcomeErr, faultErr); err != nil {
		return nil, err
	}
	return &scheduleoccurrence.Observation{
		ObservedAt:    scheduleinstant.InstantFromUnixNanos(r.observedAt.Int64),
		Admission:     task.Admission(admission),
		Liveness:      task.Liveness(liveness),
		Publication:   task.Publication(publication),
		OutcomeSHA256: outcome,
		FaultCode:     fault,
	}, nil
}

func (r *Row) releaseFact() (*scheduleoccurrence.Release, error) {
	if !allEqual([]bool{r.releasedAt.Valid, r.releaseKind.Valid, r.release.Valid}) {
		return nil, errors.New("partial release tuple")
	}
	if !r.releasedAt.Valid {
		return nil, nil
	}
	return &scheduleoccurrence.Release{
		ReleasedAt: scheduleinstant.InstantFromUnixNanos(r.releasedAt.Int64),
		Kind:       scheduleoccurrence.ReleaseKind(r.releaseKind.String),
		Ref:        r.release.String,
	}, nil
}

func allEqual(values []bool) bool {
	for _, value := range values {
		if value != values[0] {
			return false
		}
	}
	return true
}

// smallEnum range-checks a stored enum before narrowing it, so an out-of-range
// value is reported instead of wrapping into a valid one.
func smallEnum(name string, value int64) (uint8, error) {
	if value < 0 || value > math.MaxUint8 {
		return 0, fmt.Errorf("observation %s %d is out of range", name, value)
	}
	return uint8(value), nil
}

// optionalText maps NULL to the contract's empty absent value and rejects a
// stored empty string, which would otherwise be indistinguishable from NULL.
func optionalText(name string, value sql.NullString) (string, error) {
	if value.Valid && value.String == "" {
		return "", fmt.Errorf("stored empty %s", name)
	}
	return value.String, nil
}
