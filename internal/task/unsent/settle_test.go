package unsent_test

import (
	"testing"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
)

func guidance(text string) unsent.Written {
	return unsent.Written{Drafts: []unsent.Draft{{Place: unsent.Place{Use: unsent.Guidance}, Text: text}}}
}

func TestWhatASettledMessageWasMadeFromGoesOrComesBack(t *testing.T) {
	text := func(use unsent.Use, text string) unsent.Draft {
		return unsent.Draft{Place: unsent.Place{Use: use}, Text: text}
	}
	message := &unsent.Letter{Message: taskinteraction.InteractionMessage{ID: "1"}, Drafts: []unsent.Draft{text(unsent.Guidance, "use tabs")}}
	answer := []unsent.Draft{{Place: unsent.Place{Use: unsent.Answer, Question: 4}, Text: "blue"}}
	start := &unsent.Start{TaskID: "2", Brief: "go on", Budget: "30m"}
	for name, row := range map[string]struct {
		held     unsent.Written
		id       string
		giveBack bool
		want     unsent.Written
	}{
		"saved":                    {unsent.Written{Letter: message}, "1", false, unsent.Written{}},
		"another message":          {unsent.Written{Letter: message}, "3", true, unsent.Written{Letter: message}},
		"refused":                  {unsent.Written{Letter: message}, "1", true, guidance("use tabs")},
		"refused beside an answer": {unsent.Written{Letter: message, Drafts: answer}, "1", true, unsent.Written{Drafts: append(guidance("use tabs").Drafts, answer...)}},
		"created":                  {unsent.Written{Letter: message, Start: start}, "2", false, unsent.Written{Letter: message}},
		"not created":              {unsent.Written{Start: start}, "2", true, unsent.Written{Drafts: []unsent.Draft{text(unsent.Brief, "go on"), text(unsent.Budget, "30m")}}},
		"not created from guidance": {
			unsent.Written{Start: &unsent.Start{TaskID: "2", Brief: "use tabs", Guided: true, Budget: "30m"}},
			"2", true,
			unsent.Written{Drafts: []unsent.Draft{text(unsent.Guidance, "use tabs"), text(unsent.Budget, "30m")}},
		},
	} {
		if rest := row.held.Without(row.id, row.giveBack); !rest.Equal(row.want) {
			t.Errorf("%s: %+v", name, rest)
		}
	}
	if message.Drafts[0].Text != "use tabs" {
		t.Error("the message itself changed")
	}
}

func TestAPersonSeesWhatWasSentUntilItIsSettled(t *testing.T) {
	part := func(question uint64, part int) unsent.Place {
		return unsent.Place{Use: unsent.Answer, Question: question, Part: part}
	}
	held := unsent.Written{
		Drafts: []unsent.Draft{{Place: part(5, 0), Text: "later"}},
		Letter: &unsent.Letter{Question: 4, Drafts: []unsent.Draft{{Place: part(4, 0), Text: "sent"}}},
		Start:  &unsent.Start{Budget: "30m"},
	}
	for place, want := range map[unsent.Place]string{part(4, 0): "sent", part(4, 1): "", part(5, 0): "later", {Use: unsent.Brief}: "", {Use: unsent.Budget}: "30m", {Use: unsent.Guidance}: ""} {
		if shown := held.Shown(place); shown.Text != want || shown.Place != place {
			t.Errorf("%+v shows %+v, want %q", place, shown, want)
		}
	}
}

func TestGuidanceServesAsTheNextBriefUntilThereIsAnother(t *testing.T) {
	brief, late := unsent.Place{Use: unsent.Brief}, unsent.Place{Use: unsent.Guidance}
	both := unsent.Written{Drafts: append(guidance("use tabs").Drafts, unsent.Draft{Place: brief, Text: "go on"})}
	hidden := unsent.Written{Letter: &unsent.Letter{Drafts: guidance("use tabs").Drafts}}
	beside := unsent.Written{Drafts: guidance("be quick").Drafts, Letter: &unsent.Letter{Question: 4}}
	held := unsent.Written{Start: &unsent.Start{Brief: "use tabs", Guided: true, Budget: "30m"}}
	for name, row := range map[string]struct {
		written unsent.Written
		place   unsent.Place
		text    string
	}{
		"nothing":       {unsent.Written{}, brief, ""},
		"guidance":      {guidance("use tabs"), late, "use tabs"},
		"both":          {both, brief, "go on"},
		"a start of it": {held, brief, "use tabs"},
		"a message":     {hidden, brief, ""},
		"an answer":     {beside, late, "be quick"},
	} {
		place := row.written.NextBrief()
		if shown := row.written.Shown(place).Text; place != row.place || shown != row.text {
			t.Errorf("%s: %q in %+v", name, shown, place)
		}
	}
}
