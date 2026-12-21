package commandparser

import (
	"strings"
	"testing"
)

func TestRejectedArguments(t *testing.T) {
	id := strings.Repeat("b", 32)
	base := []string{"dispatch", "--budget", "1m", "--provider", "codex:exec", "--brief", "brief", "--cwd", "/workspace"}
	tests := []struct {
		name string
		argv []string
	}{
		{"unknown command", []string{"unknown"}},
		{"missing ID", []string{"collect", "--json"}},
		{"extra ID", []string{"status", id, id}},
		{"invalid ID", []string{"logs", "ABC"}},
		{"help extra", []string{"help", "unexpected"}},
		{"duplicate JSON", []string{"collect", id, "--json", "--json=false"}},
		{"duplicate global across command", []string{"--root", "/a", "collect", id, "--root", "/a"}},
		{"missing global value", []string{"--root"}},
		{"relative root", []string{"collect", id, "--root=relative"}},
		{"watch negative", []string{"collect", id, "--watch=-1ns"}},
		{"watch overflow", []string{"collect", id, "--watch=999999999999h"}},
		{"watch outside collect", []string{"status", id, "--watch=1s"}},
		{"unparsed option after end", []string{"status", "--", id, "--json"}},
	}
	for _, extra := range [][]string{
		{"--budget=0"},
		{"--budget=-1ns"},
		{"--budget=999999999999h"},
		{"--token-budget=10"},
		{"--dollar-budget=10"},
		{"--argv=anything"},
		{"--permission=unsafe"},
		{"--", "raw argument"},
		{"--id", id, "--resume-task", id},
		{"--brief", "second"},
		{"--runner", "relative"},
		{"--auto", "--provider", "codex:exec"},
	} {
		tests = append(tests, struct {
			name string
			argv []string
		}{strings.Join(extra, " "), append(append([]string(nil), base...), extra...)})
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if a, err := ParseArguments(tc.argv); err == nil {
				t.Fatalf("invalid input accepted: %+v", a)
			}
		})
	}
}

func TestNonblockingDefaultsAndHelp(t *testing.T) {
	for _, argv := range [][]string{nil, {"--help"}, {"-h"}, {"help"}, {"--version"}, {"version"}} {
		a, err := ParseArguments(argv)
		if err != nil || (a.Command != "help" && a.Command != "version") {
			t.Fatalf("help/version: %+v %v", a, err)
		}
	}
	a, err := ParseArguments([]string{"collect", strings.Repeat("c", 32), "--json"})
	if err != nil || a.Watch != 0 {
		t.Fatalf("default watch is not nonblocking: %+v %v", a, err)
	}
}
