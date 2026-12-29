package successors_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/successors"
)

var errUnread = errors.New("request is not readable")

// links maps each readable task to the task it continued. Every other claimant
// is unreadable.
type links map[string]string

type reader struct {
	links links
	read  []string
	after func()
}

func (r *reader) ReadTaskRequestContext(_ context.Context, id string) (*taskspec.TaskRecord, error) {
	r.read = append(r.read, id)
	if r.after != nil {
		r.after()
	}
	predecessor, readable := r.links[id]
	if !readable {
		return nil, errUnread
	}
	return request(id, predecessor), nil
}

func request(id, predecessor string) *taskspec.TaskRecord {
	record := &taskspec.TaskRecord{TaskID: id}
	if predecessor != "" {
		record.PriorSession = &taskspec.PriorSession{PredecessorTaskID: predecessor}
	}
	return record
}

func claimed(ids ...string) []taskfacts.SessionClaimant {
	claimants := make([]taskfacts.SessionClaimant, 0, len(ids))
	for _, id := range ids {
		claimants = append(claimants, taskfacts.SessionClaimant{TaskID: id})
	}
	return claimants
}

func TestFindSeparatesProvenFromPossibleContinuations(t *testing.T) {
	for _, test := range []struct {
		name        string
		predecessor string
		claims      []taskfacts.SessionClaimant
		links       links
		proven      []string
		unverified  []string
	}{
		{name: "nobody claimed the conversation"},
		{name: "only the task itself claimed it", claims: claimed("task")},
		{name: "one continuation", claims: claimed("task", "next"), links: links{"next": "task"}, proven: []string{"next"}},
		{name: "two continuations keep claim order", claims: claimed("second", "task", "first"), links: links{"first": "task", "second": "task"}, proven: []string{"second", "first"}},
		{name: "a grandchild is not a direct continuation", claims: claimed("task", "next", "later"), links: links{"next": "task", "later": "next"}, proven: []string{"next"}},
		{name: "an unrelated claimant is not listed", claims: claimed("task", "other"), links: links{"other": ""}},
		{name: "an unreadable claimant stays possible beside a proven one", claims: claimed("task", "gone", "next"), links: links{"next": "task"}, proven: []string{"next"}, unverified: []string{"gone"}},
		{name: "the unreadable direct predecessor is excluded", predecessor: "before", claims: claimed("before", "task")},
		{name: "a readable link excludes an older unreadable task", predecessor: "before", claims: claimed("oldest", "before", "task"), links: links{"before": "oldest"}},
		{name: "a broken link leaves an older task possible", predecessor: "before", claims: claimed("oldest", "before", "task"), unverified: []string{"oldest"}},
		{name: "links that loop still end", predecessor: "before", claims: claimed("before", "older", "task"), links: links{"before": "older", "older": "before"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			found, err := successors.Find(t.Context(), &reader{links: test.links}, request("task", test.predecessor), test.claims)
			if err != nil {
				t.Fatal(err)
			}
			var unverified []string
			for _, candidate := range found.Unverified {
				unverified = append(unverified, candidate.TaskID)
				if !errors.Is(candidate.Cause, errUnread) {
					t.Errorf("%s lost its cause: %v", candidate.TaskID, candidate.Cause)
				}
			}
			if !slices.Equal(found.TaskIDs, test.proven) || !slices.Equal(unverified, test.unverified) {
				t.Fatalf("proven %v and unverified %v, want %v and %v", found.TaskIDs, unverified, test.proven, test.unverified)
			}
		})
	}
}

func TestFindReadsOnlyTheOtherClaimants(t *testing.T) {
	source := &reader{links: links{"next": "task", "unclaimed": "task"}}
	found, err := successors.Find(t.Context(), source, request("task", "before"), claimed("task", "next"))
	if err != nil || !slices.Equal(found.TaskIDs, []string{"next"}) {
		t.Fatalf("found %+v, %v", found, err)
	}
	if !slices.Equal(source.read, []string{"next"}) {
		t.Fatalf("read %v, want only the other claimant", source.read)
	}
}

func TestFindGivesAnInterruptedCallerNoPartialAnswer(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	source := &reader{links: links{"next": "task", "second": "task"}, after: cancel}
	found, err := successors.Find(ctx, source, request("task", ""), claimed("next", "second"))
	if !errors.Is(err, context.Canceled) || len(found.TaskIDs) != 0 || len(found.Unverified) != 0 {
		t.Fatalf("interrupted lookup returned %+v, %v", found, err)
	}
}
