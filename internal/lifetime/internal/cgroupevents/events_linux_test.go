//go:build linux

package cgroupevents

import (
	"testing"
)

func TestParseCgroupEvents(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
		err   bool
	}{
		{name: "empty", input: "populated 0\nfrozen 0\n", want: true},
		{name: "populated", input: "populated 1\nfrozen 0\n", want: false},
		{name: "missing populated", input: "frozen 0\n", err: true},
		{name: "duplicate populated", input: "populated 0\npopulated 1\n", err: true},
		{name: "malformed line", input: "populated\n", err: true},
		{name: "malformed value", input: "populated yes\n", err: true},
		{name: "out of range", input: "populated 2\n", err: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := Empty([]byte(test.input))
			if test.err {
				if err == nil {
					t.Fatal("Empty returned nil error")
				}
				return
			}
			if err != nil {
				t.Fatalf("Empty error = %v", err)
			}
			if got != test.want {
				t.Fatalf("Empty = %t, want %t", got, test.want)
			}
		})
	}
}
