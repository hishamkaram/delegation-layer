package app

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
)

func TestTasksPruneArgumentValidation(t *testing.T) {
	for name, argv := range map[string][]string{
		"missing age":     {"tasks", "prune"},
		"zero age":        {"tasks", "prune", "--older-than", "0d"},
		"negative age":    {"tasks", "prune", "--older-than", "-3d"},
		"fractional age":  {"tasks", "prune", "--older-than", "1.5d"},
		"compound age":    {"tasks", "prune", "--older-than", "1h30m"},
		"seconds unit":    {"tasks", "prune", "--older-than", "90s"},
		"unknown flag":    {"tasks", "prune", "--older-than", "3d", "--force"},
		"positional":      {"tasks", "prune", "--older-than", "3d", "extra"},
		"runner override": {"tasks", "prune", "--older-than", "3d", "--runner", "/bin/true"},
		"missing action":  {"tasks"},
	} {
		if _, err := ParseArguments(argv); err == nil {
			t.Errorf("%s: %v was accepted", name, argv)
		}
	}
	parsed, err := ParseArguments([]string{"tasks", "prune", "--older-than", "30d", "--apply", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Command != "tasks" || parsed.TasksAction != "prune" || !parsed.PruneApply || !parsed.JSON || parsed.pruneAge != 30*24*time.Hour {
		t.Fatalf("parsed prune arguments = %+v", parsed)
	}
	if text, err := commandparser.HelpText([]string{"tasks", "prune"}); err != nil || !strings.Contains(text, "--older-than") || !strings.Contains(text, "--apply") {
		t.Fatalf("prune help: %v\n%s", err, text)
	}
}

func TestSchedulerRetentionIsOffWithoutTheFlag(t *testing.T) {
	if config := schedulerRetention("/root", Arguments{}, Dependencies{}, &strings.Builder{}); config.Run != nil || config.OlderThan != "" {
		t.Fatalf("retention enabled without opt-in: %+v", config)
	}
}

func TestSchedulerServeRetentionFlag(t *testing.T) {
	root := t.TempDir()
	got, err := ParseArguments([]string{"scheduler", "serve", "--root", root, "--retention-older-than", "30d"})
	if err != nil || got.SchedulerRetentionOlderThan != "30d" || got.schedulerRetentionAge != 30*24*time.Hour {
		t.Fatalf("serve flag = %+v %v", got, err)
	}
	for name, argv := range map[string][]string{
		"zero age":       {"scheduler", "serve", "--root", root, "--retention-older-than", "0d"},
		"seconds":        {"scheduler", "serve", "--root", root, "--retention-older-than", "90s"},
		"status flag":    {"scheduler", "status", "--root", root, "--retention-older-than", "30d"},
		"legacy runtime": {"scheduler", "run", "--root", root, "--retention-older-than", "30d"},
	} {
		if _, err := ParseArguments(argv); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
