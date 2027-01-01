// Package retention decides how much of a conversation is kept to be read.
package retention

import "bytes"

const (
	// MaxEntries and MaxCost bound one conversation. The oldest entries go first.
	MaxEntries = 2000
	MaxCost    = 2 << 20
	// A line that is shown costs its own record beside its text.
	lineCost = 32
	// An entry costs this much without any text.
	entryCost = 256
)

// TextCost is what keeping and showing this text takes.
func TextCost(text []byte) int { return len(text) + lineCost*bytes.Count(text, []byte{'\n'}) }

// EntryCost is what one entry takes that says these things.
func EntryCost(texts ...string) int {
	cost := entryCost
	for _, text := range texts {
		cost += TextCost([]byte(text))
	}
	return cost
}

// Exceeded reports whether the oldest entry has to go.
func Exceeded(entries, cost int) bool { return entries > MaxEntries || cost > MaxCost }

// Cut returns where to cut the only entry left when it is too large alone. It
// keeps the newer half, from the start of a line if there is one.
func Cut(text []byte) int {
	kept, start := 0, len(text)
	for start > 0 && kept < MaxCost/2 {
		start--
		kept++
		if text[start] == '\n' {
			kept += lineCost
		}
	}
	if next := bytes.IndexByte(text[start:], '\n'); start > 0 && next >= 0 && next < len(text[start:])-1 {
		return start + next + 1
	}
	return characterStart(text, start)
}

// characterStart moves a cut forward so that it splits no character.
func characterStart(text []byte, start int) int {
	for start < len(text) && text[start]&0xc0 == 0x80 {
		start++
	}
	return start
}
