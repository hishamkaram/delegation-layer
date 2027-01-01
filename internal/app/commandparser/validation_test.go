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

// A refused operand is named, with the value or form that it needs.
func TestRefusedOperandsAreNamed(t *testing.T) {
	id := strings.Repeat("b", 32)
	dispatch := []string{"dispatch", "--brief", "brief", "--cwd", "/workspace", "--budget", "1m"}
	const digest = ": invalid SHA-256 digest: must be exactly 64 lowercase hex characters"
	const form = " is not a valid ID: it must be exactly 32 lowercase hex characters"
	for name, test := range map[string]struct {
		argv []string
		want string
	}{
		"no provider for dispatch":     {dispatch, "no provider was selected; pass --provider with an ID that delegate providers lists"},
		"no provider for preflight":    {[]string{"preflight", "--cwd", "/workspace"}, "no provider was selected; pass --provider with an ID that delegate providers lists"},
		"no provider for capabilities": {[]string{"capabilities"}, "no provider was selected; pass --provider with an ID that delegate providers lists"},
		"no provider for models":       {[]string{"models"}, "no provider was selected; pass --provider with an ID that delegate providers lists"},
		"wrong provider":               {append([]string{"dispatch", "--provider", "codex"}, dispatch[1:]...), `--provider "codex" is not a provider ID such as codex:exec; delegate providers lists the IDs`},
		"models operand":               {[]string{"models", "codex:exec"}, `unexpected extra argument "codex:exec" for models`},
		"capabilities operand":         {[]string{"capabilities", "codex:exec"}, `unexpected extra argument "codex:exec" for capabilities`},
		"message ID":                   {[]string{"steer", id, "--id", "m1", "--brief", "/b"}, `--id "m1"` + form},
		"checkpoint ID":                {[]string{"checkpoint", "status", "c1"}, `checkpoint "c1"` + form},
		"workspace ID":                 {[]string{"workspace", "release", "w1"}, `workspace "w1"` + form},
		"workspace operation":          {[]string{"workspace", "status", id, "--operation", "o1"}, `--operation "o1"` + form},
		"resumed task":                 {append([]string{"dispatch", "--provider", "codex:exec", "--resume-task", "t1"}, dispatch[1:]...), `--resume-task "t1"` + form},
		"settle digest":                {[]string{"settle", id, "--confirm", "zz"}, "--confirm" + digest},
		"native-read digest":           {[]string{"native-read", "context", "--request", "-", "--root", "/state", "--expected-root", "zz"}, "--expected-root" + digest},
		"task-read digest":             {[]string{"task-read", "status", id, "--root", "/state", "--expected-root", "zz"}, "--expected-root" + digest},
		"remote usage":                 {[]string{"remote", "usage"}, "remote usage requires exactly one task ID in the form remote:ID"},
		"remote reconcile":             {[]string{"remote", "reconcile"}, "remote reconcile requires exactly one task ID in the form remote:ID"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseArguments(test.argv); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error %v, want %q", err, test.want)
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
