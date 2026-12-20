package wrapformat

import (
	"slices"
	"testing"
)

func TestWrapVerbIndexes(t *testing.T) {
	for _, tc := range []struct {
		format string
		want   []int
	}{
		{"%w: %w", []int{0, 1}},
		{"%v: %w", []int{1}},
		{"100%% %w %s %w", []int{0, 2}},
		{"%[2]w then %[1]w", []int{1, 0}},
		{"%-8s %+w", []int{1}},
		{"trailing %", nil},
		// a * width or precision consumes an argument before the verb's own.
		{"%*w %w", []int{1, 2}},
		{"%-*.*w", []int{2}},
		{"%[2]*[1]w %w", []int{0, 1}},
		{"%%*w %w", []int{0}},
	} {
		if got := wrapVerbIndexes(tc.format); !slices.Equal(got, tc.want) {
			t.Errorf("wrapVerbIndexes(%q) = %v, want %v", tc.format, got, tc.want)
		}
	}
}
