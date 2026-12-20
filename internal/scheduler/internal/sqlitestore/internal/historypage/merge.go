package historypage

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/internal/sqlitestore/internal/storedvalue"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// Merge combines two newest-first lists by endpoint. Strictly advancing
// cursors make every endpoint of a schedule unique, so an equal endpoint in
// both lists is an invariant fault.
func Merge(page contract.HistoryPage, occurrences []scheduleoccurrence.Occurrence, spans []contract.SkipSpan) (contract.HistoryPageResult, error) {
	var entries []contract.HistoryEntry
	for len(entries) <= page.Limit && (len(occurrences) > 0 || len(spans) > 0) {
		switch {
		case len(spans) == 0 || len(occurrences) > 0 && occurrences[0].Due.After(spans[0].To):
			entries = append(entries, contract.OccurrenceEntry(occurrences[0]))
			occurrences = occurrences[1:]
		case len(occurrences) == 0 || spans[0].To.After(occurrences[0].Due):
			entries = append(entries, contract.SkipEntry(spans[0]))
			spans = spans[1:]
		default:
			return contract.HistoryPageResult{}, fmt.Errorf("%w: schedule %s has two history entries at one endpoint",
				task.ErrInvariantFault, page.ScheduleID)
		}
	}
	result := contract.HistoryPageResult{Entries: entries, More: len(entries) > page.Limit}
	if result.More {
		result.Entries = entries[:page.Limit]
	}
	for _, entry := range result.Entries {
		if err := contract.ValidateHistoryEntry(page.ScheduleID, entry); err != nil {
			return contract.HistoryPageResult{}, storedvalue.Fault("history entry", err)
		}
	}
	return result, nil
}
