package search

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/history"
)

func TestTaskSearchFiltersAreExplicitDatedFields(t *testing.T) {
	query, err := Parse("codex:exec publication:committed liveness:undetermined")
	if err != nil || query.Search != "codex:exec" || query.Publication != "committed" || query.Liveness != "undetermined" {
		t.Fatalf("wrong query binding: %+v %v", query, err)
	}
	query, err = Parse("publication")
	if err != nil || query.Search != "publication" {
		t.Fatal("ordinary metadata word was incorrectly treated as a filter")
	}
	for _, input := range []string{"publication:", "status:x status:y"} {
		if _, err = Parse(input); err == nil {
			t.Fatalf("ambiguous filter accepted: %s", input)
		}
	}
}

func TestTaskSearchSelectsDeclaredHistoryOrder(t *testing.T) {
	for _, order := range []history.Order{history.OrderCreated, history.OrderObserved} {
		query, err := Parse("codex:exec order:" + string(order) + " publication:committed")
		if err != nil || query.Order != order || query.Search != "codex:exec" || query.Publication != "committed" {
			t.Fatalf("order selector lost: %+v %v", query, err)
		}
	}
	for _, text := range []string{"order:", "order:recent", "order:created order:observed"} {
		if _, err := Parse(text); err == nil {
			t.Fatalf("ambiguous history order accepted: %q", text)
		}
	}
}
