package supervisor_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
)

func TestSupervisorArguments(t *testing.T) {
	for _, action := range []string{"status", "migrate"} {
		a, err := commandparser.ParseArguments([]string{"--root", "/state", "supervisor", action, "--json"})
		if err != nil || a.Command != "supervisor" || a.SupervisorAction != action || a.Root != "/state" || !a.JSON {
			t.Fatalf("supervisor %s arguments: %+v %v", action, a, err)
		}
	}
	for _, argv := range [][]string{
		{"supervisor"},
		{"supervisor", "repair"},
		{"supervisor", "status", "extra"},
		{"supervisor", "status", "--pueue-config", "/other/pueue.yml"},
		{"supervisor", "migrate", "--runner", "/other/delegate-run"},
		{"supervisor", "status", "--pueue-config="},
	} {
		if _, err := commandparser.ParseArguments(argv); err == nil {
			t.Fatalf("invalid supervisor arguments accepted: %v", argv)
		}
	}
}

func TestSupervisorRuntimeRestartArguments(t *testing.T) {
	token := "v1:" + strings.Repeat("a", 32) + ":1:" + strings.Repeat("b", 32) + ":" + strings.Repeat("c", 64)
	a, err := commandparser.ParseArguments([]string{"supervisor", "restart", "--from-startup", token, "--json"})
	if err != nil || a.SupervisorAction != "restart" || a.SupervisorFromStartup != token || !a.JSON {
		t.Fatalf("exact restart request was changed: %+v %v", a, err)
	}
	a, err = commandparser.ParseArguments([]string{"supervisor", "status", "--runtime-restart", "--json"})
	if err != nil || !a.SupervisorRuntimeRestart || a.SupervisorAction != "status" {
		t.Fatalf("passive custody selection was changed: %+v %v", a, err)
	}
	for _, argv := range [][]string{
		{"supervisor", "restart"},
		{"supervisor", "restart", "--from-startup", ""},
		{"supervisor", "restart", "--from-startup", strings.Replace(token, ":1:", ":01:", 1)},
		{"supervisor", "status", "--from-startup", token},
		{"supervisor", "migrate", "--runtime-restart"},
	} {
		if _, err := commandparser.ParseArguments(argv); err == nil {
			t.Errorf("invalid restart selection accepted: %v", argv)
		}
	}
}

func TestSupervisorUpgradePredecessorArguments(t *testing.T) {
	op := "upgrade-v1:" + strings.Repeat("a", 32)
	a, err := commandparser.ParseArguments([]string{"supervisor", "status", "--upgrade-predecessor", op, "--json"})
	if err != nil || a.SupervisorUpgradePredecessor != op || !a.SupervisorFlags.PredecessorExplicit() || !a.JSON {
		t.Fatalf("exact predecessor selection changed: %+v err=%v", a, err)
	}
	for _, argv := range [][]string{
		{"supervisor", "status", "--upgrade-predecessor="},
		{"supervisor", "status", "--upgrade-predecessor", "bad"},
		{"supervisor", "status", "--upgrade-predecessor", strings.ToUpper(op)},
		{"supervisor", "status", "--upgrade-predecessor", op, "--runtime-restart"},
		{"supervisor", "status", "--upgrade-predecessor", op, "--runtime-restart=false"},
		{"supervisor", "migrate", "--upgrade-predecessor", op},
		{"supervisor", "ensure-owner", "--upgrade-predecessor", op},
	} {
		if _, err := commandparser.ParseArguments(argv); err == nil {
			t.Errorf("invalid predecessor request accepted: %v", argv)
		}
	}
}
