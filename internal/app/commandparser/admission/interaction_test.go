package admission_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
)

func TestParseArgumentsKeepsAnOmittedModeDistinctFromOrdinary(t *testing.T) {
	commands := [][]string{
		{"dispatch", "--provider", "claude:print", "--brief", "/brief", "--cwd", "/work", "--budget", "1m"},
		{"continue", "--task", strings.Repeat("a", 32), "--budget", "1m"},
		{"preflight", "--provider", "claude:print", "--cwd", "/work", "--budget", "1m"},
	}
	for _, command := range commands {
		for _, tc := range []struct {
			flags                []string
			interactive, omitted bool
		}{
			{nil, false, true},
			{[]string{"--interactive"}, true, false},
			{[]string{"--interactive=true"}, true, false},
			{[]string{"--interactive=false"}, false, false},
		} {
			args := append(append([]string(nil), command...), tc.flags...)
			got, err := commandparser.ParseArguments(args)
			if err != nil || got.Config.Interactive != tc.interactive || got.InteractionOmitted != tc.omitted {
				t.Errorf("%v: interactive=%t omitted=%t err=%v, want interactive=%t omitted=%t", args, got.Config.Interactive, got.InteractionOmitted, err, tc.interactive, tc.omitted)
			}
		}
		for _, flags := range [][]string{{"--interactive=maybe"}, {"--interactive", "--interactive=false"}} {
			if _, err := commandparser.ParseArguments(append(append([]string(nil), command...), flags...)); err == nil {
				t.Errorf("%s accepted %v", command[0], flags)
			}
		}
	}
}

// Forms build their request from command defaults without parsing a flag.
func TestCommandDefaultsLeaveTheModeOmitted(t *testing.T) {
	for _, command := range []string{"dispatch", "continue", "preflight"} {
		got, err := commandparser.CommandDefaults([]string{command})
		if err != nil || !got.InteractionOmitted || got.Config.Interactive {
			t.Errorf("%s defaults: interactive=%t omitted=%t err=%v", command, got.Config.Interactive, got.InteractionOmitted, err)
		}
	}
}

func TestInteractiveHelpNamesTheRealDefault(t *testing.T) {
	for command, want := range map[string]string{"dispatch": "the provider's; ordinary with --device", "preflight": "the provider's", "continue": "the predecessor's mode"} {
		help, err := commandparser.HelpText([]string{command})
		if err != nil {
			t.Fatal(err)
		}
		_, line, _ := strings.Cut(help, "--interactive")
		line, _, _ = strings.Cut(line, "\n")
		if !strings.Contains(line, "(default: "+want+")") || strings.Count(line, "default:") != 1 {
			t.Errorf("%s help line = %q", command, line)
		}
	}
}
