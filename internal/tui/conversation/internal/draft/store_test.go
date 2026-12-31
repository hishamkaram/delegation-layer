package draft

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/attach/conversation/compose"
)

func TestDraftsStayApart(t *testing.T) {
	store := New()
	guidance := Place{Task: "a"}
	answer := Place{Task: "a", Use: Answer, Question: 4, Part: 1}
	store.Put(guidance, compose.Answer{Text: "use tabs"})
	store.Put(answer, compose.Answer{Text: "blue"})
	store.Put(Place{Task: "b", Use: Answer, Question: 4, Part: 1}, compose.Answer{Text: "red"})
	store.ClearAnswer("a", 4)
	if store.At(guidance).Text != "use tabs" || !store.At(answer).Empty() || store.At(Place{Task: "b", Use: Answer, Question: 4, Part: 1}).Text != "red" {
		t.Fatalf("%+v", store.drafts)
	}
}

func TestRoomEndsWithoutDroppingADraft(t *testing.T) {
	store := New()
	full := strings.Repeat("x", maxText)
	for task := range maxTotal / maxText {
		place := Place{Task: string(rune('a' + task))}
		if store.Room(place) != maxText {
			t.Fatalf("draft %d has room for %d bytes", task, store.Room(place))
		}
		store.Put(place, compose.Answer{Text: full})
	}
	last := Place{Task: "last"}
	if store.Room(last) != 0 || store.Room(Place{Task: "a"}) != maxText {
		t.Fatalf("room %d for a new draft, %d for a kept one", store.Room(last), store.Room(Place{Task: "a"}))
	}
	store.Put(Place{Task: "a"}, compose.Answer{})
	if store.Room(last) != maxText || len(store.drafts) != maxTotal/maxText-1 {
		t.Fatal("a cleared draft still takes room")
	}
}
