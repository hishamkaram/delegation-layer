package sqlitestore

import (
	"context"
	"database/sql"
	"math"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleinstant "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/instant"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/internal/sqlitestore/internal/historypage"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/internal/sqlitestore/internal/occurrencerow"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/internal/sqlitestore/internal/storedvalue"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// History returns one schedule's occurrences and skip spans together, newest
// endpoint first, below the page's exclusive Before endpoint.
func (s *Store) History(ctx context.Context, page contract.HistoryPage) (contract.HistoryPageResult, error) {
	if err := contract.ValidateHistoryPage(page); err != nil {
		return contract.HistoryPageResult{}, err
	}
	before := int64(math.MaxInt64)
	inclusive := page.Before == nil
	if !inclusive {
		before = page.Before.UnixNano()
	}
	var result contract.HistoryPageResult
	err := s.transact(ctx, s.currentGuard, func(ctx context.Context, tx *sql.Tx) error {
		if _, _, err := scheduleState(ctx, tx, page.ScheduleID); err != nil {
			return err
		}
		occurrences, _, err := queryOccurrences(ctx, tx, page.Limit+1, `SELECT `+occurrencerow.Columns+` FROM occurrences
	WHERE schedule_id = ? AND (due_unix_nanos < ? OR (? AND due_unix_nanos = ?))
	ORDER BY due_unix_nanos DESC LIMIT ?`, page.ScheduleID, before, inclusive, before, page.Limit+1)
		if err != nil {
			return err
		}
		if err = attachHistoryResults(ctx, tx, occurrences); err != nil {
			return err
		}
		spans, err := querySkipSpans(ctx, tx, page, before, inclusive)
		if err != nil {
			return err
		}
		result, err = historypage.Merge(page, occurrences, spans)
		return err
	})
	if err != nil {
		return contract.HistoryPageResult{}, err
	}
	return result, nil
}

func querySkipSpans(ctx context.Context, tx *sql.Tx, page contract.HistoryPage, before int64, inclusive bool) ([]contract.SkipSpan, error) {
	rows, err := tx.QueryContext(ctx, `SELECT from_unix_nanos, to_unix_nanos, reason FROM skip_spans
	WHERE schedule_id = ? AND (to_unix_nanos < ? OR (? AND to_unix_nanos = ?))
	ORDER BY to_unix_nanos DESC LIMIT ?`, page.ScheduleID, before, inclusive, before, page.Limit+1)
	if err != nil {
		return nil, classify(err)
	}
	var spans []contract.SkipSpan
	err = scanEach(rows, func(rows *sql.Rows) error {
		var from, to int64
		var reason string
		if scanErr := rows.Scan(&from, &to, &reason); scanErr != nil {
			return scanErr
		}
		span := contract.SkipSpan{From: scheduleinstant.InstantFromUnixNanos(from), To: scheduleinstant.InstantFromUnixNanos(to), Reason: contract.SkipReason(reason)}
		if validErr := contract.ValidateSkipSpan(span); validErr != nil {
			return storedvalue.Fault("skip span", validErr)
		}
		spans = append(spans, span)
		return nil
	})
	return spans, err
}

// attachHistoryResults reads one bounded page from the existing cache in the
// history transaction. It never opens task directories or repairs projections.
func attachHistoryResults(ctx context.Context, tx *sql.Tx, occurrences []scheduleoccurrence.Occurrence) error {
	if len(occurrences) == 0 {
		return nil
	}
	args := make([]any, len(occurrences))
	indexes := make(map[string]int, len(occurrences))
	for i, o := range occurrences {
		args[i] = o.TaskID
		indexes[o.TaskID] = i
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
	rows, err := tx.QueryContext(ctx, `SELECT task_id,observed_at,verdict,coalesce(code,''),coalesce(outcome_sha256,''),quota_until FROM occurrence_results WHERE task_id IN (`+placeholders+`)`, args...)
	if err != nil {
		return classify(err)
	}
	return scanEach(rows, func(rows *sql.Rows) error {
		var fact scheduleoccurrence.ResultFact
		var observed int64
		var quota sql.NullInt64
		if err := rows.Scan(&fact.TaskID, &observed, &fact.Verdict, &fact.Code, &fact.OutcomeSHA256, &quota); err != nil {
			return err
		}
		fact.ObservedAt = scheduleinstant.InstantFromUnixNanos(observed)
		if quota.Valid {
			fact.QuotaNotBefore = scheduleinstant.InstantFromUnixNanos(quota.Int64)
		}
		if err := scheduleoccurrence.ValidateResultFact(fact); err != nil {
			return storedvalue.Fault("history result", err)
		}
		index, ok := indexes[fact.TaskID]
		if !ok {
			return storedvalue.Fault("history result", taskfault.ErrIdentityMismatch)
		}
		occurrences[index].Result = &fact
		return nil
	})
}
