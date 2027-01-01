package succession

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
)

func named(id string) unsent.Start { return unsent.Start{TaskID: id, Brief: "go on", Budget: "30m"} }

func TestOneGoAheadStartsAtMostOneTask(t *testing.T) {
	desk := New()
	if !desk.Begin("task", named("new")) || desk.Begin("task", named("second")) {
		t.Fatal("a second attempt started beside the first")
	}
	if _, again := desk.Repeat("task"); again {
		t.Fatal("a start that still runs was repeated")
	}
	if _, given := desk.GiveUp("task"); given {
		t.Fatal("a start that still runs was given up")
	}
	desk.Settle("task", "new", Open, "why")
	if desk.Begin("task", named("third")) {
		t.Fatal("an unclear attempt allowed another")
	}
	if held := desk.Held("task"); held == nil || held.State != Unclear || held.Start != named("new") || held.Problem != "why" {
		t.Fatalf("held %+v", held)
	}
	if desk.Settle("task", "another", Created, "") || desk.Held("task") == nil {
		t.Fatal("the answer to another start settled this one")
	}
	if !desk.Begin("other", named("new")) {
		t.Fatal("one task blocks another")
	}
}

func TestASettledStartMakesRoomForAnother(t *testing.T) {
	for _, outcome := range []Outcome{Refused, Created} {
		desk := New()
		desk.Begin("task", named("new"))
		if desk.Settle("task", "new", outcome, "why"); !desk.Begin("task", named("again")) {
			t.Errorf("%d keeps the start", outcome)
		}
	}
}

func TestOnlyAFactAboutTheTaskSettlesAStart(t *testing.T) {
	for _, row := range []struct {
		record   string
		repeated bool
		want     Outcome
	}{
		{"created", false, Created},
		{"created", true, Created},
		{"not_created", false, Refused},
		// This says nothing about the first run.
		{"not_created", true, Open},
		{"unknown", false, Open},
		{"", false, Open},
	} {
		if outcome := Judge(row.record, row.repeated); outcome != row.want {
			t.Errorf("%q, repeated %t: %d, want %d", row.record, row.repeated, outcome, row.want)
		}
	}
}

func TestAnUnclearStartIsOnlyRepeatedAsItWas(t *testing.T) {
	desk := New()
	desk.Restore("task", named("new"))
	for range 2 {
		if start, again := desk.Repeat("task"); !again || start != named("new") {
			t.Fatalf("repeated %+v", start)
		}
		if desk.Settle("task", "new", Open, "why"); desk.Begin("task", named("second")) {
			t.Fatal("an unclear repeat allowed another start")
		}
	}
}

func TestAPersonCanGiveUpAnUnclearStart(t *testing.T) {
	desk := New()
	desk.Restore("task", named("new"))
	if start, given := desk.GiveUp("task"); !given || start.TaskID != "new" {
		t.Fatalf("given up %+v", start)
	}
	if _, again := desk.Repeat("task"); again || !desk.Begin("task", named("second")) {
		t.Fatal("the start still blocks another")
	}
}
