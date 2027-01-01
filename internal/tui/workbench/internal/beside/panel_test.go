package beside

import (
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
)

func TestMain(m *testing.M) { os.Exit(goroutinecheck.Run(m)) }

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }

// screen remembers the task that is followed and whether it has the keys.
type screen struct {
	followed string
	focused  bool
}

func (s *screen) Open(id string)     { s.followed = id }
func (s *screen) Close()             { s.followed = "" }
func (s *screen) Focus(focused bool) { s.focused = focused }

func TestOnlyThePersonChangesTheConversation(t *testing.T) {
	const wide, narrow = true, false
	for _, step := range []struct {
		name string
		act  func(*Panel)
		open bool
		want screen
	}{
		{"moving in a plain list", func(p *Panel) { p.Select("a") }, false, screen{}},
		{"entering", func(p *Panel) { p.Enter("a") }, true, screen{"a", true}},
		{"back beside the list", func(p *Panel) { p.Enter("a"); p.Back(wide) }, true, screen{"a", false}},
		{"back without room", func(p *Panel) { p.Enter("a"); p.Back(narrow) }, false, screen{}},
		{"moving on", func(p *Panel) { p.Enter("a"); p.Back(wide); p.Select("b") }, true, screen{"b", false}},
		{"a row without a conversation", func(p *Panel) { p.Enter("a"); p.Back(wide); p.Select("") }, true, screen{}},
		{"past such a row", func(p *Panel) { p.Enter("a"); p.Back(wide); p.Select(""); p.Select("c") }, true, screen{"c", false}},
		{"hiding", func(p *Panel) { p.Enter("a"); p.Hide() }, false, screen{}},
	} {
		t.Run(step.name, func(t *testing.T) {
			shown := &screen{}
			panel := New(shown)
			step.act(&panel)
			if panel.Open() != step.open || *shown != step.want || panel.Focused() != step.want.focused {
				t.Fatalf("open %v, %+v", panel.Open(), *shown)
			}
		})
	}
}
