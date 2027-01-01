package editor

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// BenchmarkKey types into the longest text that a person can write.
func BenchmarkKey(b *testing.B) {
	for name, line := range map[string]string{
		"lines":     strings.Repeat("some words of text ", 5) + "\n",
		"one line":  strings.Repeat("some words of text ", 5),
		"wide text": strings.Repeat("你好吗 سلام ", 5),
		"one word":  strings.Repeat("x", 95),
	} {
		for where, key := range map[string]rune{"start": tea.KeyHome, "end": tea.KeyEnd} {
			b.Run(name+" at the "+where, func(b *testing.B) {
				e := New()
				e.Focus()
				e.SetText(strings.Repeat(line, 512<<10/len(line)))
				if err := e.Press(tea.KeyPressMsg{Code: key, Mod: tea.ModCtrl}, 1<<30); err != nil {
					b.Fatal(err)
				}
				e.Resize(100, 12)
				for b.Loop() {
					if err := e.Press(tea.KeyPressMsg{Text: "a", Code: 'a'}, 1<<30); err != nil {
						b.Fatal(err)
					}
					e.Resize(100, 12)
					_ = e.View()
				}
			})
		}
	}
}
