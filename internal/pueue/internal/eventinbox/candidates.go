package eventinbox

import (
	"sort"

	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
)

// Candidates keeps duplicate labels so the application can reject ambiguous rows.
func Candidates(jobs []queuestatus.Job, candidateIDs map[int64]struct{}) []queuestatus.Job {
	candidateLabels, candidateWithoutLabel := labelsByID(jobs, candidateIDs)
	filtered := make([]queuestatus.Job, 0, len(jobs))
	for _, job := range jobs {
		if job.Label == nil {
			if candidateWithoutLabel {
				filtered = append(filtered, job)
			}
			continue
		}
		if _, candidate := candidateLabels[*job.Label]; candidate {
			filtered = append(filtered, job)
		}
	}
	return filtered
}

func labelsByID(jobs []queuestatus.Job, candidateIDs map[int64]struct{}) (map[string]struct{}, bool) {
	candidateLabels := make(map[string]struct{}, len(candidateIDs))
	candidateWithoutLabel := false
	for _, job := range jobs {
		if _, candidate := candidateIDs[job.ID]; !candidate {
			continue
		}
		if job.Label == nil {
			candidateWithoutLabel = true
			continue
		}
		candidateLabels[*job.Label] = struct{}{}
	}
	return candidateLabels, candidateWithoutLabel
}

// Rows captures the complete queue before the caller reads the inbox.
type Rows struct{ present map[int64]struct{} }

func Index(snapshot queuestatus.QueueSnapshot) Rows {
	presentIDs := make(map[int64]struct{}, len(snapshot.Jobs))
	for _, job := range snapshot.Jobs {
		presentIDs[job.ID] = struct{}{}
	}

	return Rows{present: presentIDs}
}

func (rows Rows) Stale(candidateIDs map[int64]struct{}) []int64 {
	staleIDs := make([]int64, 0, len(candidateIDs))
	for id := range candidateIDs {
		if _, present := rows.present[id]; !present {
			staleIDs = append(staleIDs, id)
		}
	}
	if len(staleIDs) == 0 {
		return staleIDs
	}
	sort.Slice(staleIDs, func(left, right int) bool { return staleIDs[left] < staleIDs[right] })

	return staleIDs
}
