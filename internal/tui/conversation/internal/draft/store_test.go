package draft

import (
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/attach/conversation/compose"
	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
)

func answer(task string, question uint64, part int) Place {
	return Place{Task: task, Place: unsent.Place{Use: unsent.Answer, Question: question, Part: part}}
}

func TestDraftsStayApart(t *testing.T) {
	store := New()
	guidance := At("a", unsent.Guidance)
	store.Put(guidance, compose.Answer{Text: "use tabs"})
	store.Put(answer("a", 9, 0), compose.Answer{Picked: []int{1}})
	store.Put(answer("a", 4, 1), compose.Answer{Text: "blue"})
	store.Put(answer("b", 4, 1), compose.Answer{Text: "red"})
	if questions := store.Questions("a"); !slices.Equal(questions, []uint64{4, 9}) || store.Parts("a", 4) != 2 || store.Parts("a", 9) != 1 {
		t.Fatalf("drafts for the questions %v", questions)
	}
	store.Drop("a", unsent.Letter{Question: 4}.From)
	if store.At(guidance).Text != "use tabs" || !store.At(answer("a", 4, 1)).Empty() || store.At(answer("b", 4, 1)).Text != "red" {
		t.Fatalf("%+v", store.tasks)
	}
	kept := store.Of("a")
	store.Replace("a", nil)
	if len(store.Of("a")) != 0 || store.At(answer("b", 4, 1)).Text != "red" {
		t.Fatalf("%+v", store.tasks)
	}
	store.Replace("a", kept)
	if store.At(guidance).Text != "use tabs" || !slices.Equal(store.At(answer("a", 9, 0)).Picked, []int{1}) {
		t.Fatalf("%+v", store.tasks)
	}
}

func TestRoomEndsWithoutDroppingADraft(t *testing.T) {
	store := New()
	full := strings.Repeat("x", maxText)
	for question := range uint64(maxTotal / maxText) {
		place := answer("a", question+1, 0)
		if store.Room(place) != maxText {
			t.Fatalf("draft %d has room for %d bytes", question, store.Room(place))
		}
		store.Put(place, compose.Answer{Text: full})
	}
	first, last := answer("a", 1, 0), At("a", unsent.Guidance)
	if store.Room(last) != 0 || store.Room(first) != maxText || store.Room(At("b", unsent.Guidance)) != maxText {
		t.Fatalf("room %d for a new draft, %d for a kept one", store.Room(last), store.Room(first))
	}
	store.Put(first, compose.Answer{})
	if store.Room(last) != maxText || len(store.Of("a")) != maxTotal/maxText-1 {
		t.Fatal("a cleared draft still takes room")
	}
}
