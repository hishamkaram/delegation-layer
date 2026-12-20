package commandline_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/commandline"
)

func TestSupervisorUpgradeArgumentsAndCompletionArgv(t *testing.T) {
	op := "upgrade-v1:" + strings.Repeat("a", 32)
	for _, argv := range [][]string{
		{"supervisor", "ensure-owner", "--prepare-upgrade", "--json"},
		{"supervisor", "ensure-owner", "--complete-upgrade", op, "--refresh-owner", "--json"},
		{"supervisor", "ensure-owner", "--refresh-owner", "--json"},
	} {
		if _, err := app.ParseArguments(argv); err != nil {
			t.Fatalf("valid explicit upgrade request %q: %v", argv, err)
		}
	}
	for _, argv := range [][]string{
		{"supervisor", "ensure-owner", "--prepare-upgrade", "--complete-upgrade", op},
		{"supervisor", "ensure-owner", "--complete-upgrade", "arbitrary"},
		{"supervisor", "ensure-owner", "--complete-upgrade", ""},
		{"supervisor", "status", "--prepare-upgrade"},
		{"supervisor", "migrate", "--refresh-owner"},
	} {
		if _, err := app.ParseArguments(argv); err == nil {
			t.Fatalf("invalid upgrade argv accepted: %q", argv)
		}
	}
	for _, root := range []string{"", filepath.Join(t.TempDir(), "root with spaces")} {
		argv := commandline.CompletionCommand(root, op)
		parsed, err := app.ParseArguments(argv[1:])
		if err != nil || parsed.Root != root || parsed.SupervisorCompleteUpgrade != op || !parsed.SupervisorRefreshOwner || !parsed.JSON {
			t.Fatalf("completion argv changed subject: %q parsed=%+v err=%v", argv, parsed, err)
		}
		if root == "" && strings.Contains(strings.Join(argv, " "), "--root") {
			t.Fatal("default-root command fabricated a root argument")
		}
	}
}
