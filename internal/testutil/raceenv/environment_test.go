package raceenv

import (
	"os"
	"slices"
	"testing"
)

func TestPrepareKeepsDiagnosticsAndChosenDelay(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input []string
		want  []string
	}{
		{"absent", []string{"HOME=/fixture"}, []string{"HOME=/fixture", "GORACE=atexit_sleep_ms=0"}},
		{"empty", []string{}, []string{"GORACE=atexit_sleep_ms=0"}},
		{"diagnostics", []string{"GORACE=halt_on_error=1 exitcode=73", "LANG=C"}, []string{"LANG=C", "GORACE=halt_on_error=1 exitcode=73 atexit_sleep_ms=0"}},
		{"chosen delay", []string{"GORACE=atexit_sleep_ms=1500"}, []string{"GORACE=atexit_sleep_ms=1500"}},
		{"last duplicate wins", []string{"GORACE=exitcode=1", "GORACE=exitcode=2"}, []string{"GORACE=exitcode=2 atexit_sleep_ms=0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := slices.Clone(tc.input)
			if got := Prepare(tc.input); !slices.Equal(got, tc.want) {
				t.Fatalf("prepared environment = %q, want %q", got, tc.want)
			}
			if !slices.Equal(tc.input, before) {
				t.Fatal("preparation changed its input")
			}
		})
	}
}

func TestPrepareIgnoresTheProcessEnvironment(t *testing.T) {
	t.Setenv(variable, "exitcode=73")
	if got, want := Prepare(nil), []string{"GORACE=atexit_sleep_ms=0"}; !slices.Equal(got, want) {
		t.Fatalf("prepared environment = %q, want %q", got, want)
	}
}

func TestShortenChildExitsKeepsCallerOptions(t *testing.T) {
	for options, want := range map[string]string{
		"":                     "atexit_sleep_ms=0",
		"halt_on_error=1":      "halt_on_error=1 atexit_sleep_ms=0",
		"atexit_sleep_ms=1500": "atexit_sleep_ms=1500",
	} {
		t.Setenv(variable, options)
		ShortenChildExits()
		if got := os.Getenv(variable); got != want {
			t.Errorf("process options for %q = %q, want %q", options, got, want)
		}
	}
}
