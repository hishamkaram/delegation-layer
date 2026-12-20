package pagination

import (
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

// A position belongs to the displayed page until a newer load succeeds.
// Treat its back stack as immutable while a loader can hold a copy.
type Position struct {
	After string
	Back  []string
}

type Kind uint8

const (
	Idle Kind = iota
	Refresh
	Change
)

func (p Position) Destination(key, next string, kind Kind, sameSearch bool) (Position, bool) {
	if kind == Change || !sameSearch {
		return Position{}, false
	}
	switch key {
	case "n":
		if next != "" {
			return Position{After: next, Back: slices.Concat(p.Back, []string{p.After})}, true
		}
	case "p":
		if len(p.Back) > 0 {
			last := len(p.Back) - 1
			return Position{After: p.Back[last], Back: p.Back[:last]}, true
		}
	}
	return Position{}, false
}

func Cursor(entries []ui.Entry, cursor int, previous string, hasPrevious, selectFirst bool) int {
	if selectFirst {
		cursor = 0
	} else if hasPrevious {
		for i, entry := range entries {
			if entry.ID == previous {
				cursor = i
				break
			}
		}
	}
	if cursor >= len(entries) {
		cursor = max(0, len(entries)-1)
	}
	return cursor
}
