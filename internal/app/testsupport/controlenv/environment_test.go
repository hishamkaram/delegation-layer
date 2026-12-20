package controlenv

import (
	"slices"
	"strings"
	"testing"
)

func TestAppControlFixturePreservesRaceDiagnostics(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"default", "", "atexit_sleep_ms=0"},
		{"diagnostics", "halt_on_error=1 exitcode=73", "halt_on_error=1 exitcode=73 atexit_sleep_ms=0"},
		{"explicit delay", "atexit_sleep_ms=1500", "atexit_sleep_ms=1500"},
		{"explicit zero", "exitcode=73:atexit_sleep_ms=0", "exitcode=73:atexit_sleep_ms=0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			environment := []string{"HOME=/fixture"}
			if tc.input != "" {
				environment = append(environment, "GORACE="+tc.input)
			}
			before := slices.Clone(environment)
			var got []string
			for _, entry := range Snapshot(environment) {
				if value, found := strings.CutPrefix(entry, "GORACE="); found {
					got = append(got, value)
				}
			}
			if !slices.Equal(got, []string{tc.want}) {
				t.Fatalf("fixture race options = %q, want exactly %q", got, tc.want)
			}
			if !slices.Equal(environment, before) {
				t.Fatal("control preparation changed its captured environment")
			}
		})
	}
}
