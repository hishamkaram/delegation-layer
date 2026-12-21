package admission_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

func TestParseArgumentsResourceGuards(t *testing.T) {
	commands := [][]string{
		{"dispatch", "--provider", "claude:print", "--brief", "/brief", "--cwd", "/work", "--budget", "1m"},
		{"continue", "--task", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "--budget", "1m"},
	}
	cases := []struct {
		flags []string
		want  resourceadmission.GuardPolicy
	}{
		{},
		{[]string{"--cpu-guard=false"}, resourceadmission.GuardPolicy{DisableCPU: true}},
		{[]string{"--memory-guard=false"}, resourceadmission.GuardPolicy{DisableMemory: true}},
		{[]string{"--cpu-guard=false", "--memory-guard=false"}, resourceadmission.GuardPolicy{DisableCPU: true, DisableMemory: true}},
		{[]string{"--cpu-guard=true", "--memory-guard=true"}, resourceadmission.GuardPolicy{}},
	}
	for _, command := range commands {
		for _, tc := range cases {
			args := append(append([]string(nil), command...), tc.flags...)
			got, err := commandparser.ParseArguments(args)
			if err != nil || got.ResourceGuards != tc.want {
				t.Errorf("%v: policy=%+v err=%v want%+v", args, got.ResourceGuards, err, tc.want)
			}
		}
	}
	if (commandparser.Arguments{}).ResourceGuards != (resourceadmission.GuardPolicy{}) {
		t.Fatal("zero arguments disabled guards")
	}
}

func TestParseArgumentsRejectResourceGuardsOutsideAdmission(t *testing.T) {
	for _, command := range [][]string{{"preflight"}, {"models"}, {"providers"}, {"status", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}, {"supervisor", "status"}, {"scheduler", "serve"}, {"schedule", "list"}, {"workspace", "list"}, {"remote", "list"}, {"devices", "list"}} {
		for _, flag := range []string{"--cpu-guard=false", "--memory-guard=true"} {
			args := append(append([]string(nil), command...), flag)
			if _, err := commandparser.ParseArguments(args); err == nil {
				t.Errorf("unsupported command accepted %v", args)
			}
		}
	}
	for _, flag := range []string{"--cpu-guard=invalid", "--memory-guard=invalid"} {
		if _, err := commandparser.ParseArguments([]string{"continue", "--task", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", flag}); err == nil {
			t.Errorf("invalid flag accepted %s", flag)
		}
	}
}
