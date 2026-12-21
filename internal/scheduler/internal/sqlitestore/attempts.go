package sqlitestore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/internal/sqlitestore/internal/occurrencerow"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/internal/sqlitestore/internal/storedvalue"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

var _ contract.ReliabilityStore = (*Store)(nil)

func (s *Store) RecordAttempt(ctx context.Context, id string, f scheduleoccurrence.AttemptFailure) error {
	if err := recordid.ValidateTaskID(id); err != nil {
		return err
	}
	if err := scheduleoccurrence.ValidateAttempt(f); err != nil {
		return err
	}
	encoded, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return s.transact(ctx, s.currentGuard, func(ctx context.Context, tx *sql.Tx) error {
		var prior []byte
		err := tx.QueryRowContext(ctx, "SELECT attempt_json FROM occurrence_attempts WHERE task_id = ?", id).Scan(&prior)
		if err == nil {
			if !bytes.Equal(prior, encoded) {
				return storedvalue.Fault("attempt", errors.New("immutable attempt changed"))
			}
			return normalizeResultAttempt(ctx, tx, id)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return classify(err)
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO occurrence_attempts(task_id,attempt_json) VALUES (?,?)", id, encoded)
		if err != nil {
			return classify(err)
		}
		return normalizeResultAttempt(ctx, tx, id)
	})
}

func (s *Store) RecordResult(ctx context.Context, f scheduleoccurrence.ResultFact) error {
	if err := scheduleoccurrence.ValidateResultFact(f); err != nil {
		return err
	}
	return s.transact(ctx, s.currentGuard, func(ctx context.Context, tx *sql.Tx) error {
		var verdict string
		var reference sql.NullString
		err := tx.QueryRowContext(ctx, "SELECT verdict,outcome_sha256 FROM occurrence_results WHERE task_id = ?", f.TaskID).Scan(&verdict, &reference)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return classify(err)
		}
		if verdict != "" && verdict != "unknown" && f.Verdict == "unknown" {
			return nil
		}
		if verdict == "committed" || verdict == "rejected" {
			if f.Verdict == "unknown" || f.Verdict == "closed_without_outcome" {
				return nil
			}
			if verdict != f.Verdict || reference.String != f.OutcomeSHA256 {
				return storedvalue.Fault("result", errors.New("terminal outcome projection changed"))
			}
			return normalizeResultAttempt(ctx, tx, f.TaskID)
		}
		if writeErr := upsertResultProjection(ctx, tx, f); writeErr != nil {
			return writeErr
		}
		return normalizeResultAttempt(ctx, tx, f.TaskID)
	})
}

// The transaction owner decides whether replacement is allowed; this primitive
// stores only that approved projection, preserving its monotonic observed time.
func upsertResultProjection(ctx context.Context, tx *sql.Tx, f scheduleoccurrence.ResultFact) error {
	var quota sql.NullInt64
	if !f.QuotaNotBefore.IsZero() {
		quota = sql.NullInt64{Int64: f.QuotaNotBefore.UnixNano(), Valid: true}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO occurrence_results(task_id,observed_at,verdict,code,outcome_sha256,quota_until) VALUES (?,?,?,?,?,?)
 ON CONFLICT(task_id) DO UPDATE SET observed_at=excluded.observed_at,verdict=excluded.verdict,code=excluded.code,outcome_sha256=excluded.outcome_sha256,quota_until=excluded.quota_until WHERE excluded.observed_at > occurrence_results.observed_at`, f.TaskID, f.ObservedAt.UnixNano(), f.Verdict, nullableText(f.Code), nullableText(f.OutcomeSHA256), quota)
	return classify(err)
}

// normalizeResultAttempt joins the scheduler's two independent durable facts.
// Their arrival order cannot become attribution authority. Only the derived
// failure code changes; verdict, outcome reference, advice and notification
// claims keep their original owners and immutable evidence.
func normalizeResultAttempt(ctx context.Context, tx *sql.Tx, id string) error {
	var code sql.NullString
	var encoded []byte
	err := tx.QueryRowContext(ctx, `SELECT r.code,a.attempt_json FROM occurrence_results r
 JOIN occurrence_attempts a ON a.task_id=r.task_id
 WHERE r.task_id=? AND r.verdict IN ('rejected','not_created','closed_without_outcome')`, id).Scan(&code, &encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return classify(err)
	}
	var attempt scheduleoccurrence.AttemptFailure
	if err = controlrecord.DecodeStrict(encoded, &attempt); err != nil {
		return storedvalue.Fault("attempt", err)
	}
	if err = scheduleoccurrence.ValidateAttempt(attempt); err != nil {
		return storedvalue.Fault("attempt", err)
	}
	effective := scheduleoccurrence.EffectiveFailureCode(code.String, &attempt)
	if effective == code.String {
		return nil
	}
	_, err = tx.ExecContext(ctx, "UPDATE occurrence_results SET code=? WHERE task_id=?", effective, id)
	return classify(err)
}

// ReconciliationPage pages immutable occurrence identities, not just active
// reservations. Repeating rounds revisits late publications without launching.
func (s *Store) ReconciliationPage(ctx context.Context, scheduleID, after string, limit int) ([]scheduleoccurrence.Occurrence, bool, error) {
	if scheduleID != "" {
		if err := recordid.ValidateTaskID(scheduleID); err != nil {
			return nil, false, err
		}
	}
	if after != "" {
		if err := recordid.ValidateTaskID(after); err != nil {
			return nil, false, err
		}
	}
	if limit < 1 || limit > contract.MaxPageLimit {
		return nil, false, errors.New("invalid reconciliation page limit")
	}
	var occurrences []scheduleoccurrence.Occurrence
	var more bool
	err := s.transact(ctx, s.currentGuard, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		occurrences, more, err = queryOccurrences(ctx, tx, limit, `SELECT `+occurrencerow.Columns+` FROM occurrences WHERE task_id > ? AND (? = '' OR schedule_id = ?) AND NOT EXISTS (SELECT 1 FROM occurrence_results r WHERE r.task_id=occurrences.task_id AND r.verdict IN ('committed','rejected','not_created')) ORDER BY task_id LIMIT ?`, after, scheduleID, scheduleID, limit+1)
		return err
	})
	return occurrences, more, err
}
