package succession

import "testing"

func TestOneGoAheadStartsAtMostOneTask(t *testing.T) {
	desk := New()
	if !desk.Begin("task", "new") || desk.Begin("task", "second") {
		t.Fatal("a second attempt started beside the first")
	}
	if desk.Settle("task", "unknown", "why") != Open || desk.Begin("task", "third") {
		t.Fatal("an unclear attempt allowed another")
	}
	if successor, state, problem, found := desk.Held("task"); !found || state != Unclear || successor != "new" || problem != "why" {
		t.Fatalf("held %q %d %q %t", successor, state, problem, found)
	}
	if !desk.Begin("other", "new") {
		t.Fatal("one task blocks another")
	}
	if desk.Settle("other", "not_created", "why") != Refused || !desk.Begin("other", "again") || desk.Settle("other", "created", "why") != Created {
		t.Fatal("a refused attempt cannot be repeated")
	}
	if desk.Settle("task", "", "why") != Open {
		t.Fatal("an answer without a fact counts as proof")
	}
}
